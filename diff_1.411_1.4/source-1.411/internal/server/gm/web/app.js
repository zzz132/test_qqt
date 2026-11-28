"use strict";

const API_BASE = "/gm/api";
const ACCOUNT_PAGE_SIZE = 20;
const ONLINE_PAGE_SIZE = 50;
const ITEM_PAGE_SIZE = 10;
const PET_PAGE_SIZE = 20;
const PURPLE_DIAMOND_IDENTITY = 8192;

let currentTab = "online";
let accounts = [];
let onlineUsers = [];
let onlinePage = 1;
let onlineTotalPages = 1;
let onlineCount = 0;
let onlineLoading = false;
let onlineRefreshPending = false;
let onlineSearchTimer = 0;
let accountPage = 1;
let accountTotalPages = 1;
let accountSearchTimer = 0;
let accountRequest = 0;
const identitySelectedAccounts = new Map();
let identityBatchSending = false;
let accountDetail = null;
let itemPage = 1;
let inventoryPage = 1;
let itemCatalogRequest = 0;
let itemTotal = 0;
let itemKinds = [];
let itemCatalog = [];
let petCatalog = [];
const petMetadata = new Map();
let petPage = 1;
let petTotal = 0;
let petCatalogRequest = 0;
let petSearchTimer = 0;
let catalogSearchTimer = 0;
let competitiveRanks = null;
let adventurePointMaximum = 10000000000000;
let adventurePointMinimum = -47195712785;
let managedIdentities = [];
let penalties = [];
let pendingPenalty = null;
let ipBans = [];
let playerRankings = null;
const rewardSelectedUsers = new Map();
const rewardSelectedItems = new Map();
let rewardUserMatches = [];
let rewardItemMatches = [];
let rewardUserPage = 1;
let rewardUserPages = 1;
let rewardItemPage = 1;
let rewardItemPages = 1;
let rewardUserRequest = 0;
let rewardItemRequest = 0;
let rewardUserSearchTimer = 0;
let rewardItemSearchTimer = 0;
let rewardSending = false;
let broadcastSending = false;
const operationHistory = {
    broadcast: { page: 1, pages: 1, request: 0 },
    rewards: { page: 1, pages: 1, request: 0 }
};

async function loadCompetitiveRanks() {
    if (!competitiveRanks) {
        const data = await fetchAPI("/progression");
        competitiveRanks = data.competitive_ranks;
        adventurePointMaximum = data.adventure_max_points ?? data.adventure_ranks[data.adventure_ranks.length - 1].max_points;
        adventurePointMinimum = data.adventure_min_points ?? -47195712785;
        document.getElementById("initialAdventurePoints").max = adventurePointMaximum;
        managedIdentities = data.identities;
    }
    return competitiveRanks;
}

function identityOptions(selected) {
    return managedIdentities.map(option => `<option value="${option.value}" ${option.value === selected ? "selected" : ""}>${escapeHtml(option.label)}</option>`).join("");
}

async function loadIdentityOptions() {
    try {
        await loadCompetitiveRanks();
        const filter = document.getElementById("accountIdentityFilter");
        const current = filter.value;
        filter.innerHTML = '<option value="">全部身份</option>' + identityOptions(null);
        filter.value = current;
        renderAccounts();
    } catch (error) { console.error("加载身份选项失败:", error); }
}

function rankOptions(selected) {
    return competitiveRanks.map(rank => `<option value="${rank.degree}" ${rank.degree === selected ? "selected" : ""}>Lv.${rank.degree} · ${escapeHtml(rank.title)} · 第${rank.sub_level}阶</option>`).join("");
}

function updateRankPointBounds(degreeId, pointsId, adjust) {
    const rank = competitiveRanks?.find(entry => entry.degree === Number(document.getElementById(degreeId).value));
    if (!rank) return;
    const points = document.getElementById(pointsId);
    points.min = rank.min_points;
    points.max = rank.max_points;
    if (adjust) points.value = rank.min_points;
    const help = document.getElementById(`${pointsId}Range`);
    if (help) help.textContent = `当前等级积分范围：${rank.min_points.toLocaleString()}～${rank.max_points.toLocaleString()}`;
}

function showToast(message, type = "success") {
    const toast = document.getElementById("toast");
    // 弹窗打开时把 toast 移进该弹窗，否则它会被遮罩挡在后面看不见。
    const host = document.querySelector("dialog[open]") || document.querySelector(".container");
    host.append(toast);
    toast.textContent = message;
    toast.className = `toast ${type} show`;
    setTimeout(() => {
        toast.className = "toast";
    }, 3000);
}

async function fetchAPI(url, options = {}, behavior = {}) {
    try {
        const requestOptions = { ...options };
        if (requestOptions.body) {
            requestOptions.headers = { "Content-Type": "application/json", ...(requestOptions.headers || {}) };
        }
        const response = await fetch(API_BASE + url, requestOptions);
        const data = response.status === 204 ? null : await response.json().catch(() => null);
        if (!response.ok) {
            throw new Error(data?.error || `HTTP ${response.status}`);
        }
        return data;
    } catch (error) {
        // History panels render their own local error text. A quiet read must
        // not replace the grant-success toast with a generic request failure.
        if (!behavior.quiet) showToast(`请求失败: ${error.message}`, "error");
        throw error;
    }
}

function initTabs() {
    const tabButtons = document.querySelectorAll(".tab-btn[data-tab]");
    const tabContents = document.querySelectorAll(".tab-content");
    tabButtons.forEach(button => {
        button.addEventListener("click", () => {
            const tabName = button.dataset.tab;
            tabButtons.forEach(item => item.classList.remove("active"));
            tabContents.forEach(content => content.classList.remove("active"));
            button.classList.add("active");
            document.getElementById(tabName + "Tab").classList.add("active");
            currentTab = tabName;
            history.replaceState(null, "", "#" + tabName);
            loadTabData(tabName);
        });
    });
}

async function loadTabData(tab) {
    switch (tab) {
        case "online":
            await loadOnlineUsers();
            break;
        case "accounts":
            await Promise.all([loadAccounts(), loadIdentityOptions()]);
            break;
        case "settings":
            await Promise.all([loadSettings(), loadRegistrations(), loadRegistrationReward()]);
            break;
        case "bans":
            await Promise.all([loadPenalties(), loadIPBans()]);
            break;
        case "rewards":
            renderRewardSelection();
            await Promise.all([loadRewardUsers(), loadRewardCatalog(), loadOperationHistory("rewards")]);
            break;
        case "broadcast":
            await loadOperationHistory("broadcast");
            break;
        case "rankings":
            await loadPlayerRankings();
            break;
        case "gameSettings":
            await loadGameSettings();
            break;
        case "chatFilter":
            await loadChatFilter();
            break;
        case "patrol":
            await loadPatrolActions();
            break;
        case "security":
            await loadSecurityObservations();
            break;
    }
}

async function loadOnlineUsers(automatic = false) {
    if (onlineLoading) {
        if (!automatic) onlineRefreshPending = true;
        return;
    }
    onlineLoading = true;
    const requestedPage = onlinePage;
    try {
        const query = new URLSearchParams({ page: String(requestedPage), page_size: String(ONLINE_PAGE_SIZE) });
        const search = document.getElementById("onlineSearch").value.trim();
        if (search) query.set("q", search);
        const data = await fetchAPI(`/online-users?${query}`);
        if (requestedPage !== onlinePage) return;
        onlinePage = Number(data.page) || 1;
        onlineTotalPages = Math.max(1, Number(data.total_pages) || 0);
        onlineCount = Number(data.count) || 0;
        onlineUsers = data.users || [];
        renderOnlineUsers();
    } catch (error) {
        console.error("加载在线用户失败:", error);
    } finally {
        onlineLoading = false;
        if (onlineRefreshPending) {
            onlineRefreshPending = false;
            await loadOnlineUsers();
        }
    }
}

function renderOnlineUsers() {
    const container = document.getElementById("onlineUsers");
    document.getElementById("onlineCount").textContent = onlineCount;
    document.getElementById("onlinePage").textContent = `第 ${onlinePage} / ${onlineTotalPages} 页`;
    document.getElementById("onlinePrev").disabled = onlinePage <= 1;
    document.getElementById("onlineNext").disabled = onlinePage >= onlineTotalPages;
    if (onlineUsers.length === 0) {
        const search = document.getElementById("onlineSearch").value.trim();
        container.innerHTML = `<p class="empty-message">${search ? "没有匹配的在线用户" : "当前没有在线用户"}</p>`;
        return;
    }
    container.innerHTML = onlineUsers.map(user => `
        <div class="user-card">
            <div class="user-info">
                <div class="user-name">${escapeHtml(user.nickname || "未命名")}</div>
                <div class="user-details">UIN: ${user.uin} · PlayerID: ${user.player_id || "—"} · ${user.room_id ? `房间 ${user.room_id}` : user.room_status === "room_state_mismatch" ? `房间状态异常（连接记录 ${Number(user.session_room_id) || 0}）` : "大厅"}</div>
            </div>
            <div class="action-buttons">
                <span class="status-online">●</span>
                <button type="button" class="btn-primary" data-online-reward="${user.uin}">发奖励</button>
                <button type="button" class="btn-danger" data-online-ban="${user.uin}">封号</button>
                <button type="button" class="btn-secondary" data-online-ip="${escapeAttribute(user.remote_address || "")}" ${user.remote_address ? "" : "disabled"}>封 IP</button>
            </div>
        </div>
    `).join("");
    container.querySelectorAll("[data-online-ban]").forEach(button => button.addEventListener("click", () => {
        const uin = Number(button.dataset.onlineBan);
        const user = onlineUsers.find(entry => entry.uin === uin);
        openPenaltyEditor({ uin, nickname: user?.nickname, kind: "ban", permanent: true });
    }));
    container.querySelectorAll("[data-online-ip]").forEach(button => button.addEventListener("click", () => {
        document.querySelector("[data-tab='bans']").click();
        fillIPBan({ ip: button.dataset.onlineIp, permanent: true });
    }));
    container.querySelectorAll("[data-online-reward]").forEach(button => button.addEventListener("click", () => {
        selectRewardUser(onlineUsers.find(user => user.uin === Number(button.dataset.onlineReward)));
    }));
}

async function loadAccounts() {
    const requestID = ++accountRequest;
    try {
        const search = document.getElementById("searchInput").value.trim();
        const query = new URLSearchParams({
            page: String(accountPage),
            page_size: String(ACCOUNT_PAGE_SIZE)
        });
        if (search) query.set("q", search);
        const identity = document.getElementById("accountIdentityFilter").value;
        if (identity !== "") query.set("identity", identity);
        const data = await fetchAPI(`/accounts?${query}`);
        if (requestID !== accountRequest) return;
        const responsePage = Number(data.page) || 1;
        accountTotalPages = Math.max(1, Number(data.total_pages) || 0);
        if (Number(data.total_count) > 0 && responsePage > accountTotalPages) {
            accountPage = accountTotalPages;
            await loadAccounts();
            return;
        }
        accountPage = Math.min(responsePage, accountTotalPages);
        accounts = data.accounts || [];
        document.getElementById("accountResult").textContent = `共 ${Number(data.total_count) || 0} 个账号`;
        renderAccounts();
    } catch (error) {
        console.error("加载账号失败:", error);
    }
}

function renderAccounts() {
    const container = document.getElementById("accountsList");
    document.getElementById("accountPage").textContent = `第 ${accountPage} / ${accountTotalPages} 页`;
    document.getElementById("accountPrev").disabled = accountPage <= 1;
    document.getElementById("accountNext").disabled = accountPage >= accountTotalPages;
    renderIdentitySelection();
    if (accounts.length === 0) {
        container.innerHTML = '<p class="empty-message">没有找到账号</p>';
        return;
    }
    container.innerHTML = accounts.map(account => {
        const isOnline = account.online === true;
        return `
            <div class="account-card">
                <div class="account-selection-info">
                    <input type="checkbox" data-identity-account="${account.uin}" aria-label="选择 ${escapeAttribute(account.nickname || "未命名")}（${account.uin}）" ${identitySelectedAccounts.has(account.uin) ? "checked" : ""} ${identityBatchSending ? "disabled" : ""}>
                <div class="account-info">
                    <div class="account-name">${escapeHtml(account.nickname)}</div>
                    <div class="account-details">
                        UIN: ${account.uin} · 身份: ${escapeHtml(accountIdentityLabel(account.identity))} · 等级: ${account.degree} · 积分: ${account.points} · 道具: ${account.inventory_count ?? 0}
                        <span class="${isOnline ? "status-online" : "status-offline"}">${isOnline ? "在线" : "离线"}</span>
                        ${account.remote_address || account.registration_ip ? `<span>${account.remote_address ? "在线 IP" : "注册 IP"}: ${escapeHtml(account.remote_address || account.registration_ip)}</span>` : ""}
                    </div>
                </div>
                </div>
                <div class="action-buttons">
                    <button type="button" class="btn-primary" data-action="reward" data-uin="${account.uin}">发奖励</button>
                    <button type="button" class="btn-secondary" data-action="view" data-uin="${account.uin}">管理</button>
                    <button type="button" class="btn-danger" data-action="ban" data-uin="${account.uin}">封号</button>
                    <button type="button" class="btn-secondary" data-action="ban-ip" data-uin="${account.uin}" ${account.remote_address || account.registration_ip ? "" : 'disabled title="未记录该账号的 IP"'}>封 IP</button>
                    <button type="button" class="btn-danger" data-action="delete" data-uin="${account.uin}">删除</button>
                </div>
            </div>`;
    }).join("");
    container.querySelectorAll("[data-identity-account]").forEach(input => input.addEventListener("change", () => {
        const uin = Number(input.dataset.identityAccount);
        if (input.checked) {
            if (identitySelectedAccounts.size >= 100) {
                input.checked = false;
                showToast("最多选择 100 个账号", "error");
                return;
            }
            identitySelectedAccounts.set(uin, accounts.find(account => account.uin === uin));
        } else {
            identitySelectedAccounts.delete(uin);
        }
        renderIdentitySelection();
    }));
    container.querySelectorAll("[data-action='view']").forEach(button => {
        button.addEventListener("click", () => viewAccount(Number(button.dataset.uin)));
    });
    container.querySelectorAll("[data-action='delete']").forEach(button => {
        button.addEventListener("click", () => deleteAccount(Number(button.dataset.uin)));
    });
    container.querySelectorAll("[data-action='reward']").forEach(button => {
        button.addEventListener("click", () => selectRewardUser(accounts.find(account => account.uin === Number(button.dataset.uin))));
    });
    container.querySelectorAll("[data-action='ban']").forEach(button => button.addEventListener("click", () => {
        const account = accounts.find(entry => entry.uin === Number(button.dataset.uin));
        if (account) openPenaltyEditor({ uin: account.uin, nickname: account.nickname, kind: "ban", permanent: true });
    }));
    container.querySelectorAll("[data-action='ban-ip']").forEach(button => button.addEventListener("click", () => banAccountIP(button)));
}

async function banAccountIP(button) {
    const account = accounts.find(entry => entry.uin === Number(button.dataset.uin));
    const ip = account?.remote_address || account?.registration_ip;
    if (!ip || button.disabled) return;
    const source = account.remote_address ? "当前在线 IP" : "记录的注册 IP（不代表最近登录 IP）";
    if (!confirm(`永久封禁 ${account.nickname || account.uin} 的${source} ${ip}？\n同一 IP 下的所有账号都会被断开并禁止连接。`)) return;
    button.disabled = true;
    try {
        const result = await fetchAPI("/ip-bans", { method: "PUT", body: JSON.stringify({ ip, permanent: true, reason: `GM 管理列表：账号 ${account.uin}` }) });
        showToast(`已封禁 IP ${result.entry?.ip || ip}，断开 ${result.kicked || 0} 个连接`);
        await Promise.all([loadIPBans(), loadOnlineUsers(), loadAccounts()]);
    } catch (error) { console.error("封 IP 失败:", error); }
    finally { if (button.isConnected) button.disabled = false; }
}

function accountIdentityLabel(value) {
    const identity = Number(value) || 0;
    if (identity === 0) return "平民";
    if (identity === PURPLE_DIAMOND_IDENTITY) return "紫钻";
    const managed = managedIdentities.find(option => option.value === identity);
    if (managed) return managed.label;
    const titles = [[262144, "网管"], [1048576, "防挂大队长"], [131072, "巡查"], [65536, "裁判"], [524288, "主播"]]
        .filter(([bit]) => (identity & bit) && !(bit === 131072 && (identity & 1048576))).map(([, label]) => label);
    return titles.length ? titles.join(" / ") : `其他身份（${identity}）`;
}

function renderIdentitySelection() {
    const selectedOnPage = accounts.filter(account => identitySelectedAccounts.has(account.uin)).length;
    const selectPage = document.getElementById("accountSelectPage");
    selectPage.checked = accounts.length > 0 && selectedOnPage === accounts.length;
    selectPage.indeterminate = selectedOnPage > 0 && selectedOnPage < accounts.length;
    selectPage.disabled = identityBatchSending || accounts.length === 0;
    document.getElementById("identitySelectedCount").textContent = `已选择 ${identitySelectedAccounts.size} 个账号`;
    document.getElementById("clearIdentitySelection").disabled = identityBatchSending || !identitySelectedAccounts.size;
    document.getElementById("editIdentityBatch").disabled = identityBatchSending || !identitySelectedAccounts.size;
    const container = document.getElementById("identitySelectedAccounts");
    container.innerHTML = Array.from(identitySelectedAccounts.values(), account => `<button type="button" class="btn-secondary" data-remove-identity-account="${account.uin}" ${identityBatchSending ? "disabled" : ""} aria-label="取消选择 ${escapeAttribute(account.nickname || "未命名")}（${account.uin}）">${escapeHtml(account.nickname || "未命名")} · ${account.uin} ×</button>`).join("");
    container.querySelectorAll("[data-remove-identity-account]").forEach(button => button.addEventListener("click", () => {
        identitySelectedAccounts.delete(Number(button.dataset.removeIdentityAccount));
        renderAccounts();
    }));
}

async function openIdentityBatchEditor() {
    if (identityBatchSending || !identitySelectedAccounts.size) return;
    try {
        await loadCompetitiveRanks();
        const target = document.getElementById("identityBatchTarget");
        target.innerHTML = '<option value="">请选择目标身份</option>' + identityOptions(null);
        document.getElementById("identityBatchCount").textContent = `已选择 ${identitySelectedAccounts.size} 个账号。`;
        renderIdentityBatchPreview();
        document.getElementById("identityBatchModal").showModal();
    } catch (error) { console.error("打开批量身份调整失败:", error); }
}

function renderIdentityBatchPreview() {
    const value = document.getElementById("identityBatchTarget").value;
    const target = value === "" ? null : managedIdentities.find(option => option.value === Number(value));
    const captain = target && (target.value & 1048576);
    document.getElementById("submitIdentityBatch").disabled = identityBatchSending || !target || (captain && identitySelectedAccounts.size !== 1);
    document.getElementById("identityBatchHint").textContent = !target ? "选择目标身份后，确认下方调整内容。"
        : target.value === 0 ? "将所选账号设为平民，并清除限时紫钻身份。"
        : target.value === PURPLE_DIAMOND_IDENTITY ? "将所选账号设为永久紫钻。"
        : captain ? "防挂大队长限1人，转授后原任转为巡查。身份经验1.8倍，每日5万糖币，每周一北京时间00:00自动转为巡查。"
        : `将所选账号设为${target.label}，附带紫钻。主播+紫钻45%、巡查+紫钻50%、主播兼巡查+紫钻65%；主播身份每月1日重置，另授巡查保留。`;
    const rows = Array.from(identitySelectedAccounts.values(), account => `<tr><td>${account.uin}</td><td>${escapeHtml(account.nickname || "未命名")}</td><td>${escapeHtml(accountIdentityLabel(account.identity))}</td><td>${escapeHtml(target?.label || "待选择")}</td></tr>`).join("");
    document.getElementById("identityBatchPreview").innerHTML = `<table class="registration-table"><thead><tr><th>UIN</th><th>昵称</th><th>当前身份</th><th>调整后</th></tr></thead><tbody>${rows}</tbody></table>`;
}

function closeIdentityBatchModal() {
    if (!identityBatchSending) document.getElementById("identityBatchModal").close();
}

async function saveIdentityBatch(event) {
    event.preventDefault();
    if (identityBatchSending || !identitySelectedAccounts.size || !event.target.reportValidity()) return;
    const identity = Number(document.getElementById("identityBatchTarget").value);
    const target = managedIdentities.find(option => option.value === identity);
    if (!target || document.getElementById("identityBatchTarget").value === "") return;
	if ((identity & 1048576) && identitySelectedAccounts.size !== 1) {
		showToast("防挂大队长只能授予一个账号", "error");
		return;
	}
    const uins = Array.from(identitySelectedAccounts.keys());
    identityBatchSending = true;
    document.getElementById("identityBatchFields").disabled = true;
    document.getElementById("closeIdentityBatchModal").disabled = true;
    document.getElementById("identityBatchResult").textContent = "";
    renderAccounts();
    try {
        const result = await fetchAPI("/accounts/identities", { method: "POST", body: JSON.stringify({ uins, identity }) });
        identitySelectedAccounts.clear();
        document.getElementById("identityBatchModal").close();
        document.getElementById("identityBatchResult").textContent = `已将 ${result.account_count} 个账号调整为${target.label}。`;
        showToast(`所选账号已调整为${target.label}`);
        await loadAccounts();
    } catch (error) { console.error("批量调整身份失败:", error); }
    finally {
        identityBatchSending = false;
        document.getElementById("identityBatchFields").disabled = false;
        document.getElementById("closeIdentityBatchModal").disabled = false;
        renderIdentityBatchPreview();
        renderAccounts();
    }
}

function selectRewardUser(user) {
    if (!user || rewardSending) return;
    if (!rewardSelectedUsers.has(user.uin) && rewardSelectedUsers.size >= 100) {
        showToast("最多选择 100 个用户", "error");
        return;
    }
    rewardSelectedUsers.set(user.uin, user);
    document.getElementById("rewardScope").value = "selected";
    document.querySelector("[data-tab='rewards']").click();
}

function renderRewardPagination(prefix, page, pages) {
    document.getElementById(`${prefix}Page`).textContent = `第 ${page} / ${pages} 页`;
    document.getElementById(`${prefix}Prev`).disabled = page <= 1;
    document.getElementById(`${prefix}Next`).disabled = page >= pages;
}

async function loadRewardUsers(quiet = false) {
    const requestID = ++rewardUserRequest;
    const query = new URLSearchParams({ page: String(rewardUserPage), page_size: String(ACCOUNT_PAGE_SIZE), q: document.getElementById("rewardUserSearch").value.trim() });
    try {
        const data = await fetchAPI(`/accounts?${query}`, {}, { quiet });
        if (requestID !== rewardUserRequest) return true;
        rewardUserPages = Math.max(1, Number(data.total_pages) || 0);
        if (rewardUserPage > rewardUserPages) {
            rewardUserPage = rewardUserPages;
            return await loadRewardUsers(quiet);
        }
        rewardUserMatches = data.accounts || [];
        document.getElementById("rewardUserResult").textContent = `共 ${Number(data.total_count) || 0} 个账号`;
        renderRewardPagination("rewardUser", rewardUserPage, rewardUserPages);
        renderRewardUsers();
        return true;
    } catch (error) { console.error("加载奖励用户失败:", error); return false; }
}

function renderRewardUsers() {
    const container = document.getElementById("rewardUsers");
    container.innerHTML = rewardUserMatches.length ? rewardUserMatches.map(user => `
        <label class="reward-user"><input type="checkbox" data-reward-user="${user.uin}" ${rewardSelectedUsers.has(user.uin) ? "checked" : ""}>
            <span class="user-info"><strong>${escapeHtml(user.nickname || "未命名")}</strong><span class="user-details">UIN ${user.uin} · 糖币 ${Number(user.money || 0).toLocaleString()}</span></span>
        </label>`).join("") : '<p class="empty-message">没有找到用户。</p>';
    container.querySelectorAll("[data-reward-user]").forEach(input => input.addEventListener("change", () => {
        const uin = Number(input.dataset.rewardUser);
        if (input.checked) {
            if (rewardSelectedUsers.size >= 100) {
                input.checked = false;
                showToast("最多选择 100 个用户", "error");
                return;
            }
            rewardSelectedUsers.set(uin, rewardUserMatches.find(user => user.uin === uin));
        } else {
            rewardSelectedUsers.delete(uin);
        }
        renderRewardSelection();
    }));
}

function renderRewardSelection() {
    const scope = document.getElementById("rewardScope").value;
    const automaticRecipients = scope === "all" || scope === "online" || scope === "recent7d";
    document.getElementById("rewardUserSelection").hidden = automaticRecipients;
    document.getElementById("clearRewardUsers").hidden = automaticRecipients;
    document.getElementById("rewardScopeHelp").textContent = scope === "online"
        ? "赠送给发放开始时的全体在线用户，不受搜索、分页和 100 人选取上限影响。"
        : scope === "recent7d"
        ? "最近168小时内成功登录小区的玩家，包含当前离线玩家。记录从本功能安装后开始积累；旧登录历史不会按资料修改时间冒充。"
        : "全员赠送包含发放开始时已注册的所有账号，不受搜索、分页和在线状态影响。";
    document.getElementById("rewardSelectedCount").textContent = `已选择 ${rewardSelectedUsers.size} 个用户，最多 100 个。`;
    const container = document.getElementById("rewardSelectedUsers");
    container.innerHTML = Array.from(rewardSelectedUsers.values(), user => `<button type="button" class="btn-secondary" data-remove-reward-user="${user.uin}" aria-label="移除 ${escapeAttribute(user.nickname || "未命名")}（${user.uin}）">${escapeHtml(user.nickname || "未命名")} · ${user.uin} ×</button>`).join("");
    container.querySelectorAll("[data-remove-reward-user]").forEach(button => button.addEventListener("click", () => {
        rewardSelectedUsers.delete(Number(button.dataset.removeRewardUser));
        renderRewardUsers();
        renderRewardSelection();
    }));
    updateRewardSummary();
}

async function loadRewardCatalog() {
    const requestID = ++rewardItemRequest;
    const query = new URLSearchParams({ q: document.getElementById("rewardItemSearch").value.trim(), kind: document.getElementById("rewardItemKind").value, offset: String((rewardItemPage - 1) * ITEM_PAGE_SIZE), limit: String(ITEM_PAGE_SIZE) });
    try {
        const data = await fetchAPI(`/items?${query}`);
        if (requestID !== rewardItemRequest) return;
        rewardItemPages = Math.max(1, Math.ceil((Number(data.total) || 0) / ITEM_PAGE_SIZE));
        if (rewardItemPage > rewardItemPages) {
            rewardItemPage = rewardItemPages;
            await loadRewardCatalog();
            return;
        }
        rewardItemMatches = data.items || [];
        const kindSelect = document.getElementById("rewardItemKind");
        const kind = kindSelect.value;
        kindSelect.innerHTML = '<option value="">全部分类</option>' + (data.kinds || []).map(value => `<option value="${escapeAttribute(value)}">${escapeHtml(kindLabel(value))}</option>`).join("");
        kindSelect.value = kind;
        document.getElementById("rewardItemResult").textContent = `共 ${Number(data.total) || 0} 种道具`;
        renderRewardPagination("rewardItem", rewardItemPage, rewardItemPages);
        renderRewardCatalog();
    } catch (error) { console.error("加载奖励道具失败:", error); }
}

function renderRewardCatalog() {
    const container = document.getElementById("rewardCatalog");
    container.innerHTML = rewardItemMatches.length ? rewardItemMatches.map(item => `
        <article class="management-row">${itemImage(item, item.name)}
            <div class="management-copy"><strong>${escapeHtml(item.name)}</strong><small>ID ${item.id} · ${escapeHtml(kindLabel(item.kind))}</small></div>
            <button type="button" class="btn-secondary" data-reward-add-item="${item.id}" ${rewardSending || rewardSelectedItems.has(item.id) || item.reward_blocked_reason || item.id < 1 || item.id > 65535 ? "disabled" : ""}>${rewardSelectedItems.has(item.id) ? "已添加" : "＋ 添加"}</button>
        </article>`).join("") : '<p class="empty-message">没有找到道具。</p>';
    container.querySelectorAll("[data-reward-add-item]").forEach(button => button.addEventListener("click", () => {
        if (rewardSending) return;
        if (rewardSelectedItems.size >= 100) { showToast("最多发放 100 种道具", "error"); return; }
        const item = rewardItemMatches.find(entry => entry.id === Number(button.dataset.rewardAddItem));
        if (!item || item.reward_blocked_reason) return;
        rewardSelectedItems.set(item.id, { ...item, quantity: 1, available_period: 4294967295 });
        renderRewardItems();
        renderRewardCatalog();
    }));
    document.getElementById("rewardItemSelectionCount").textContent = `已添加 ${rewardSelectedItems.size} 种道具，可继续添加。`;
}

function gmItemPeriodLabel(period) {
    return Number(period) === 2592000 ? "30天" : "永久";
}

function gmItemPeriodOptions(keep = false) {
    return `${keep ? '<option value="keep">保持原期限</option>' : ''}<option value="4294967295">永久</option><option value="2592000">30天</option>`;
}

function inventoryItemTerm(item) {
    if (!item.buy_time || item.available_period === 4294967295) return "永久";
    const remaining = item.buy_time + item.available_period - Math.floor(Date.now() / 1000);
    return remaining > 0 ? `剩余${Math.ceil(remaining / 86400)}天` : "已到期";
}

function renderRewardItems() {
    const container = document.getElementById("rewardItems");
    container.innerHTML = rewardSelectedItems.size ? Array.from(rewardSelectedItems.values(), item => `
        <article class="management-row">${itemImage(item, item.name)}
            <div class="management-copy"><strong>${escapeHtml(item.name)}</strong><small>ID ${item.id}</small></div>
            <div class="quantity-control"><input type="number" min="1" max="99999" step="1" value="${item.quantity}" required data-reward-quantity="${item.id}" aria-label="${escapeAttribute(item.name)}每人数量"></div>
            <select data-reward-period="${item.id}" aria-label="${escapeAttribute(item.name)}期限">${gmItemPeriodOptions()}</select>
            <button type="button" class="btn-danger" data-reward-remove-item="${item.id}">移除</button>
        </article>`).join("") : '<p class="empty-message">尚未添加道具，可只发糖币。</p>';
    container.querySelectorAll("[data-reward-quantity]").forEach(input => input.addEventListener("input", () => {
        rewardSelectedItems.get(Number(input.dataset.rewardQuantity)).quantity = Number(input.value);
        updateRewardSummary();
    }));
    container.querySelectorAll("[data-reward-period]").forEach(input => {
        input.value = String(rewardSelectedItems.get(Number(input.dataset.rewardPeriod)).available_period ?? 4294967295);
        input.addEventListener("change", () => {
            rewardSelectedItems.get(Number(input.dataset.rewardPeriod)).available_period = Number(input.value);
            updateRewardSummary();
        });
    });
    container.querySelectorAll("[data-reward-remove-item]").forEach(button => button.addEventListener("click", () => {
        rewardSelectedItems.delete(Number(button.dataset.rewardRemoveItem));
        renderRewardItems();
        renderRewardCatalog();
    }));
    updateRewardSummary();
}

function rewardDescription() {
    const money = Number(document.getElementById("rewardMoney").value);
    const parts = money > 0 ? [`糖币 ${money.toLocaleString()}`] : [];
    for (const item of rewardSelectedItems.values()) parts.push(`${item.name} × ${item.quantity}（${gmItemPeriodLabel(item.available_period)}）`);
    return parts.join("，");
}

function updateRewardSummary() {
    const money = Number(document.getElementById("rewardMoney").value);
    const valid = Number.isInteger(money) && money >= 0 && money <= 99999999 &&
        Array.from(rewardSelectedItems.values()).every(item => Number.isInteger(item.quantity) && item.quantity >= 1 && item.quantity <= 99999 && [0, 2592000, 4294967295].includes(item.available_period ?? 0));
    const scope = document.getElementById("rewardScope").value;
    const hasRecipients = scope === "all" || scope === "online" || scope === "recent7d" || rewardSelectedUsers.size > 0;
    const recipients = scope === "all" ? "全部已注册账号（包含离线）" : scope === "online" ? "全体在线用户" : scope === "recent7d" ? "近7天成功登录账号（包含离线）" : `${rewardSelectedUsers.size} 个用户`;
    document.getElementById("sendReward").textContent = scope === "all" ? "一键赠送所有人" : scope === "online" ? "赠送全体在线用户" : scope === "recent7d" ? "赠送近7天活跃玩家" : "发放奖励";
    document.getElementById("sendReward").disabled = rewardSending || !valid || !hasRecipients || (!money && !rewardSelectedItems.size);
    document.getElementById("rewardSummary").textContent = rewardSending ? "正在发放，请稍候…" : valid && hasRecipients && (money || rewardSelectedItems.size)
        ? `向 ${recipients}发放，每人：${rewardDescription()}` : "请选择用户并填写有效奖励。";
}

async function sendReward(event) {
    event.preventDefault();
    if (rewardSending || document.getElementById("sendReward").disabled || !event.target.reportValidity()) return;
    const scope = document.getElementById("rewardScope").value;
    const grant = { ...(scope === "all" ? { all_accounts: true } : scope === "online" ? { all_online: true } : scope === "recent7d" ? { all_recent_7d: true } : { uins: Array.from(rewardSelectedUsers.keys()) }), money: Number(document.getElementById("rewardMoney").value), items: Array.from(rewardSelectedItems.values(), item => ({ item_id: item.id, quantity: item.quantity, available_period: item.available_period ?? 4294967295 })) };
    const description = rewardDescription();
    const users = Array.from(rewardSelectedUsers.values(), user => `${user.nickname || "未命名"}（${user.uin}）`).join("、");
    const recipients = scope === "all" ? "全部已注册账号（包含离线，不受搜索和分页限制）" : scope === "online" ? "发放开始时的全体在线用户（不受搜索和分页限制）" : scope === "recent7d" ? "最近168小时成功登录小区的账号（包含离线；上线前旧登录不会自动计入）" : `以下 ${grant.uins.length} 个用户：\n${users}`;
    if (!confirm(`向${recipients}发放奖励？\n\n每人：${description}`)) return;
    rewardSending = true;
    document.getElementById("rewardFields").disabled = true;
    document.getElementById("rewardResult").textContent = "";
    document.getElementById("rewardResult").classList.remove("error");
    updateRewardSummary();
    try {
        let result;
        try {
            result = await fetchAPI("/rewards", { method: "POST", body: JSON.stringify(grant) });
        } catch (error) {
            document.getElementById("rewardResult").textContent = `发放失败：${error.message}。填写的奖励已保留。`;
            document.getElementById("rewardResult").classList.add("error");
            console.error("发放奖励失败:", error);
            return;
        }
        // The POST committed the batch. From here the grant is a fact, so a
        // later list/history refresh must never be reported as a failed grant.
        const successMessage = `已向 ${result.recipient_count} 个用户发放奖励。\n每人：${description}`;
        document.getElementById("rewardResult").textContent = successMessage;
        document.getElementById("rewardResult").classList.remove("error");
        document.getElementById("rewardMoney").value = 0;
        rewardSelectedItems.clear();
        renderRewardItems();
        renderRewardCatalog();
        operationHistory.rewards.page = 1;
        let usersOK = true, historyOK = true;
        try {
            [usersOK, historyOK] = await Promise.all([loadRewardUsers(true), loadOperationHistory("rewards")]);
        } catch (error) {
            usersOK = historyOK = false;
            console.error("发放后刷新失败:", error);
        }
        const refreshWarnings = [];
        if (usersOK === false) refreshWarnings.push("列表");
        if (historyOK === false) refreshWarnings.push("发放历史");
        if (refreshWarnings.length === 0) {
            showToast("奖励已发放");
        } else {
            const label = refreshWarnings.join("和");
            document.getElementById("rewardResult").textContent = `${successMessage}\n奖励已发放；${label}刷新失败，请稍后点击刷新查看。`;
            showToast(`奖励已发放，但${label}刷新失败，请稍后刷新`, "error");
        }
    }
    finally {
        rewardSending = false;
        document.getElementById("rewardFields").disabled = false;
        renderRewardCatalog();
        updateRewardSummary();
    }
}

async function viewAccount(uin) {
    try {
        [accountDetail] = await Promise.all([fetchAPI(`/accounts/${uin}`), loadCompetitiveRanks()]);
        itemPage = 1;
        inventoryPage = 1;
        petPage = 1;
        petTotal = 0;
        ++itemCatalogRequest;
        ++petCatalogRequest;
        petMetadata.clear();
        petCatalog = [];
        showAccountModal();
        await Promise.all([loadItemCatalog(), loadPetCatalog()]);
    } catch (error) {
        console.error("加载账号详情失败:", error);
    }
}

// Mode-rank progression mirrors game.PatternLevelForPoints: the badge is
// derived from the running score against the cumulative thresholds, so the
// GM selects a level and the save writes that level's entry score. A level
// the operator did not touch is omitted from the payload so a save never
// resets scores the player earned in play.
const patternLevelThresholds = [500, 2000, 10000, 50000, 100000, 200000];
const patternModeSelects = [
    ["editPatternBun", "bun_mode_score", 1],
    ["editPatternMatch", "match_mode_score", 2],
    ["editPatternSculpture", "sculpture_mode_score", 3]
];

function patternLevelForPoints(points) {
    let level = 1;
    for (const threshold of patternLevelThresholds) {
        if (points < threshold) break;
        level++;
    }
    return Math.min(level, 7);
}

function patternLevelScore(level) {
    const clamped = Math.min(Math.max(1, Math.floor(level) || 1), 7);
    return clamped <= 1 ? 0 : patternLevelThresholds[clamped - 2];
}

function currentPatternLevel(mode) {
    const records = (accountDetail && accountDetail.profile && accountDetail.profile.pattern_points) || [];
    const record = records.find((entry) => entry.game_mode === mode);
    return patternLevelForPoints(record ? record.points : 0);
}

function patternLevelField(id, label, mode) {
    const level = currentPatternLevel(mode);
    const options = Array.from({ length: 7 }, (_, index) => {
        const value = index + 1;
        return `<option value="${value}" ${value === level ? "selected" : ""}>Lv.${value} · ${patternLevelScore(value).toLocaleString()} 分</option>`;
    }).join("");
    return `<div class="form-group"><label for="${id}">${label}</label><select id="${id}" data-original-level="${level}">${options}</select></div>`;
}

function changedPatternScores() {
    const payload = {};
    for (const [id, field] of patternModeSelects) {
        const select = document.getElementById(id);
        if (!select) continue;
        if (String(Number(select.value)) !== select.dataset.originalLevel) {
            payload[field] = patternLevelScore(Number(select.value));
        }
    }
    return payload;
}

function showAccountModal() {
    const modal = document.getElementById("accountModal");
    const profile = accountDetail.profile;
    const game = profile.game_info;
    const purpleExpires = accountDetail.purple_diamond_expires_unix;
    const purpleStatus = (profile.identity & PURPLE_DIAMOND_IDENTITY) ? "永久紫钻" : purpleExpires ? "限时紫钻" : "未开通";
    const purpleExpiry = purpleExpires ? new Intl.DateTimeFormat("zh-CN", {
        timeZone: "Asia/Shanghai", year: "numeric", month: "2-digit", day: "2-digit",
        hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23"
    }).format(new Date(purpleExpires * 1000)) : "—";
    document.getElementById("modalTitle").textContent = `账号管理 - ${profile.nickname}（${accountDetail.uin}）`;
    document.getElementById("modalBody").innerHTML = `
        <nav class="account-modal-tabs" aria-label="账号管理功能">
            <button type="button" class="account-modal-tab active" data-account-tab="profile">人物资料</button>
            <button type="button" class="account-modal-tab" data-account-tab="inventory">背包道具</button>
            <button type="button" class="account-modal-tab" data-account-tab="pets">宠物管理</button>
        </nav>

        <div class="management-heading">
            <p class="field-help">清空会先踢出该玩家，再移除背包道具、装备、宠物和所选图鉴祝福；糖币、经验与人物资料保留。</p>
            <label for="resetCodexScope">图鉴范围<select id="resetCodexScope"><option value="all">清空所有</option><option value="s">清空 S 级</option></select></label>
            <button type="button" class="btn-danger" data-action="reset-collections">一键清空背包、图鉴、宠物栏</button>
        </div>
        <details id="collectionResetHistory"><summary>查看清空日志（最近 50 条）</summary><button type="button" class="btn-secondary" data-action="reset-history">刷新日志</button><div id="collectionResetLogs" class="management-list"></div></details>

        <section class="account-modal-panel active" data-account-panel="profile">
            <form id="editAccountForm" class="account-form-grid">
                ${formField("editUIN", "UIN", accountDetail.uin, "text", "readonly")}
                ${formField("editPlayerID", "PlayerID", profile.player_id, "text", "readonly")}
                ${formField("editNickname", "昵称", profile.nickname, "text", 'maxlength="16" required')}
                ${formField("purpleDiamondStatus", "当前紫钻状态", purpleStatus, "text", "readonly")}
                ${formField("purpleDiamondExpiry", "有效限时紫钻到期（北京时间）", purpleExpiry, "text", "readonly")}
                <div class="form-group"><label for="editGender">性别</label><select id="editGender"><option value="0" ${profile.gender === 0 ? "selected" : ""}>女性</option><option value="1" ${profile.gender === 1 ? "selected" : ""}>男性</option></select></div>
                <div class="form-group"><label for="editDegree">竞技等级</label><select id="editDegree" required>${rankOptions(game.degree)}</select></div>
                <div class="form-group"><label for="editPoints">竞技积分</label><input id="editPoints" type="number" value="${game.points}" required><p id="editPointsRange" class="field-help"></p></div>
                ${formField("editAdventurePoints", "探险勇气", game.extended_points, "number", `min="${adventurePointMinimum}" max="${adventurePointMaximum}" step="1" required`)}
                ${formField("editMoney", "QQ糖币", game.money, "number", 'min="0" max="99999999" required')}
                ${formField("editHonor", "声望", profile.honor ?? 0, "number", 'min="0" max="4294967295" step="1" required')}
                ${formField("editWins", "胜场", game.wins, "number", 'min="0" max="4294967295" required')}
                ${formField("editLosses", "败场", game.losses, "number", 'min="0" max="4294967295" required')}
                ${formField("editDraws", "平场", game.draws, "number", 'min="0" max="4294967295" required')}
                ${patternLevelField("editPatternBun", "包子模式等级", 1)}
                ${patternLevelField("editPatternMatch", "比武模式等级", 2)}
                ${patternLevelField("editPatternSculpture", "英雄模式等级", 3)}
                <div class="form-group"><label for="editIdentity">永久身份</label><select id="editIdentity">${identityOptions(profile.identity)}</select></div>
                <div class="form-group form-group-wide"><label for="editMarriageLoyalty">婚姻亲密度</label><div class="loyalty-row"><input type="number" id="editMarriageLoyalty" min="0" max="21000" value="${accountDetail.marriage ? accountDetail.marriage.loyalty : ""}" ${accountDetail.marriage ? "" : "disabled placeholder=\"未结婚\""}><span class="field-help">${accountDetail.marriage ? `当前等级 Lv.${accountDetail.marriage.level} · 上限 21000` : "该账号暂未结婚"}</span></div></div>
                <div class="form-group form-group-wide"><label for="editPassword">重置登录密码</label><input type="password" id="editPassword" minlength="6" maxlength="16" pattern="[!-~]{6,16}" placeholder="留空表示不修改"><p class="field-help">服务端不保存明文，原密码不会显示。</p></div>
                <div class="form-group form-group-wide"><label class="checkbox-line"><input type="checkbox" id="editTutorial" ${profile.tutorial_completed ? "checked" : ""}> 已完成新手教程</label></div>
                <div class="modal-actions form-group-wide"><button id="cancelAccountEdit" type="button" class="btn-secondary">关闭</button><button type="submit" class="btn-primary">保存资料</button></div>
            </form>
        </section>

        <section class="account-modal-panel" data-account-panel="inventory">
            <div class="management-heading"><div><h3>当前背包</h3><p id="inventorySummary" class="field-help"></p></div><div class="pagination"><button id="inventoryPrev" type="button" class="btn-secondary">上一页</button><span id="inventoryPage" aria-live="polite">第 1 / 1 页</span><button id="inventoryNext" type="button" class="btn-secondary">下一页</button></div></div>
            <div id="inventoryList" class="management-list"></div>
            <div class="management-divider"></div>
            <div class="management-heading"><div><h3>添加道具</h3><p class="field-help">从当前客户端物品表中选择。</p></div></div>
            <div class="catalog-controls">
                <input type="search" id="itemSearch" placeholder="按 ID、名称或描述搜索">
                <select id="itemKind"><option value="">全部分类</option></select>
            </div>
            <div class="catalog-toolbar"><span id="itemSummary">正在读取道具目录…</span><div class="pagination"><button id="itemPrev" type="button" class="btn-secondary">上一页</button><span id="itemPage">第 1 / 1 页</span><button id="itemNext" type="button" class="btn-secondary">下一页</button></div></div>
            <div id="itemCatalog" class="management-list"></div>
        </section>

        <section class="account-modal-panel" data-account-panel="pets">
            <div class="management-heading"><div><h3>已有宠物</h3><p class="field-help">移除宠物需要账号离线。</p></div></div>
            <div id="ownedPets" class="management-list"></div>
            <div class="management-divider"></div>
            <div class="management-heading"><div><h3>生成宠物</h3><p class="field-help">宠物实体和背包中的宠物卡是两套数据。</p></div></div>
            <div class="catalog-controls single"><input type="search" id="petSearch" placeholder="按名称或宠物类型 ID 搜索"></div>
            <div class="catalog-toolbar"><span id="petSummary">正在读取宠物目录…</span><div class="pagination"><button id="petPrev" type="button" class="btn-secondary" disabled>上一页</button><span id="petPage" aria-live="polite">第 1 / 1 页</span><button id="petNext" type="button" class="btn-secondary" disabled>下一页</button></div></div>
            <div id="petCatalog" class="catalog-grid"></div>
        </section>`;

    bindAccountModalEvents();
    updateRankPointBounds("editDegree", "editPoints", false);
    renderInventory();
    renderOwnedPets();
    if (!modal.open) modal.showModal();
}

function formField(id, label, value, type, attributes) {
    return `<div class="form-group"><label for="${id}">${label}</label><input type="${type}" id="${id}" value="${escapeAttribute(value)}" ${attributes}></div>`;
}

function bindAccountModalEvents() {
    const body = document.getElementById("modalBody");
    document.getElementById("collectionResetHistory").addEventListener("toggle", event => {
        if (event.target.open) loadCollectionResetHistory().catch(console.error);
    });
    body.querySelectorAll("[data-account-tab]").forEach(button => {
        button.addEventListener("click", () => selectAccountPanel(button.dataset.accountTab));
    });
    document.getElementById("cancelAccountEdit").addEventListener("click", closeModal);
    document.getElementById("editAccountForm").addEventListener("submit", saveAccount);
    document.getElementById("editDegree").addEventListener("change", () => updateRankPointBounds("editDegree", "editPoints", true));
    document.getElementById("itemSearch").addEventListener("input", () => {
        clearTimeout(catalogSearchTimer);
        ++itemCatalogRequest;
        catalogSearchTimer = setTimeout(() => {
            itemPage = 1;
            loadItemCatalog();
        }, 250);
    });
    document.getElementById("itemKind").addEventListener("change", () => {
        itemPage = 1;
        loadItemCatalog();
    });
    document.getElementById("itemPrev").addEventListener("click", () => changeItemPage(itemPage - 1));
    document.getElementById("itemNext").addEventListener("click", () => changeItemPage(itemPage + 1));
    document.getElementById("inventoryPrev").addEventListener("click", () => { inventoryPage--; renderInventory(); });
    document.getElementById("inventoryNext").addEventListener("click", () => { inventoryPage++; renderInventory(); });
    document.getElementById("petPrev").addEventListener("click", () => changePetPage(petPage - 1));
    document.getElementById("petNext").addEventListener("click", () => changePetPage(petPage + 1));
    document.getElementById("petSearch").addEventListener("input", () => {
        clearTimeout(petSearchTimer);
        ++petCatalogRequest;
        petSearchTimer = setTimeout(() => { petPage = 1; loadPetCatalog().catch(console.error); }, 250);
    });
}

async function handleAccountModalAction(event) {
    const button = event.target.closest("button[data-action]");
    if (!button || button.disabled) return;
    button.disabled = true;
    try {
        const action = button.dataset.action;
        if (action === "reset-collections") await resetPlayerCollections();
        if (action === "reset-history") await loadCollectionResetHistory();
        if (action === "update-item") await updateInventory(button);
        if (action === "remove-item") await removeInventory(Number(button.dataset.itemId));
        if (action === "grant-item") await grantItem(button);
        if (action === "grant-pet") await grantPet(Number(button.dataset.petTypeId), button.dataset.name);
        if (action === "remove-pet") await removePet(Number(button.dataset.petId));
    } catch (error) {
        console.error("账号操作失败:", error);
    } finally {
        if (button.isConnected) button.disabled = false;
    }
}

function selectAccountPanel(name) {
    document.querySelectorAll("[data-account-tab]").forEach(button => button.classList.toggle("active", button.dataset.accountTab === name));
    document.querySelectorAll("[data-account-panel]").forEach(panel => panel.classList.toggle("active", panel.dataset.accountPanel === name));
}

async function saveAccount(event) {
    event.preventDefault();
    const uin = accountDetail.uin;
    const updates = {
        nickname: document.getElementById("editNickname").value.trim(),
        gender: Number(document.getElementById("editGender").value),
        degree: Number(document.getElementById("editDegree").value),
        points: Number(document.getElementById("editPoints").value),
        adventure_points: Number(document.getElementById("editAdventurePoints").value),
        money: Number(document.getElementById("editMoney").value),
        honor: Number(document.getElementById("editHonor").value),
        identity: Number(document.getElementById("editIdentity").value),
        wins: Number(document.getElementById("editWins").value),
        losses: Number(document.getElementById("editLosses").value),
        draws: Number(document.getElementById("editDraws").value),
        tutorial_completed: document.getElementById("editTutorial").checked
    };
    const loyaltyInput = document.getElementById("editMarriageLoyalty");
    if (accountDetail.marriage && loyaltyInput && !loyaltyInput.disabled) {
        const loyalty = Number(loyaltyInput.value);
        if (Number.isInteger(loyalty) && loyalty >= 0 && loyalty <= 21000 && loyalty !== accountDetail.marriage.loyalty) {
            updates.marriage_loyalty = loyalty;
        }
    }
    Object.assign(updates, changedPatternScores());
    try {
        accountDetail = await fetchAPI(`/accounts/${uin}`, { method: "PUT", body: JSON.stringify(updates) });
        const password = document.getElementById("editPassword").value;
        if (password) {
            accountDetail = await fetchAPI(`/accounts/${uin}/password`, { method: "PUT", body: JSON.stringify({ password }) });
            document.getElementById("editPassword").value = "";
        }
        showToast("账号资料已更新，重新登录后生效");
        const loyaltyInput = document.getElementById("editMarriageLoyalty");
        if (accountDetail.marriage && loyaltyInput && !loyaltyInput.disabled) {
            loyaltyInput.value = accountDetail.marriage.loyalty;
        }
        syncAccountSummary();
        await loadAccounts();
    } catch (error) {
        console.error("保存失败:", error);
    }
}

function renderInventory() {
    const container = document.getElementById("inventoryList");
    if (!container || !accountDetail) return;
    const inventory = accountDetail.profile.inventory || [];
    const metadata = new Map((accountDetail.inventory_items || []).map(item => [item.id, item]));
    const pages = Math.max(1, Math.ceil(inventory.length / ITEM_PAGE_SIZE));
    inventoryPage = Math.max(1, Math.min(inventoryPage, pages));
    renderRewardPagination("inventory", inventoryPage, pages);
    document.getElementById("inventorySummary").textContent = `共 ${inventory.length} 种道具，修改数量上限99999。默认保留期限和锻造；选择30天将从更新时重新计时。在线客户端请重登核对库存。`;
    if (inventory.length === 0) {
        container.innerHTML = '<p class="empty-message">背包为空。可以从下方目录添加道具。</p>';
        return;
    }
    container.innerHTML = inventory.slice((inventoryPage - 1) * ITEM_PAGE_SIZE, inventoryPage * ITEM_PAGE_SIZE).map(item => {
        const detail = metadata.get(item.id);
        const name = detail?.name || `物品 ${item.id}`;
        return `<article class="management-row">
            <div class="management-copy"><strong>${escapeHtml(name)}</strong><small>ID ${item.id} · ${escapeHtml(kindLabel(detail?.kind || "unknown"))} · ${inventoryItemTerm(item)}</small></div>
            <select data-inventory-period aria-label="${escapeAttribute(name)}更新期限">${gmItemPeriodOptions(true)}</select>
            <div class="quantity-control"><input type="number" min="1" max="99999" value="${item.quantity}" aria-label="${escapeAttribute(name)}数量"><button type="button" class="btn-secondary" data-action="update-item" data-item-id="${item.id}">更新</button></div>
            <button type="button" class="btn-danger" data-action="remove-item" data-item-id="${item.id}">移除</button>
        </article>`;
    }).join("");
}

async function updateInventory(button) {
    const itemID = Number(button.dataset.itemId);
    const quantity = Number(button.closest(".management-row").querySelector("input").value);
    if (!Number.isInteger(quantity) || quantity < 1 || quantity > 99999) {
        showToast("道具数量必须在 1 到 99999 之间", "error");
        return;
    }
    const period = button.closest(".management-row").querySelector("[data-inventory-period]").value;
    const update = { quantity, ...(period === "keep" ? {} : { available_period: Number(period) }) };
    accountDetail = await fetchAPI(`/accounts/${accountDetail.uin}/inventory/${itemID}`, { method: "PUT", body: JSON.stringify(update) });
    renderInventory();
    renderItemCatalog(itemCatalog);
    syncAccountSummary();
    showToast(`道具 ${itemID} 的数量已更新`);
}

async function removeInventory(itemID) {
    if (!confirm(`确定从背包移除道具 ${itemID}？相关装备槽也会清除。`)) return;
    accountDetail = await fetchAPI(`/accounts/${accountDetail.uin}/inventory/${itemID}`, { method: "DELETE" });
    renderInventory();
    renderItemCatalog(itemCatalog);
    syncAccountSummary();
    showToast(`道具 ${itemID} 已移除`);
}

async function loadItemCatalog() {
    if (!accountDetail || !document.getElementById("itemCatalog")) return;
    const request = ++itemCatalogRequest;
    const uin = accountDetail.uin;
    const search = document.getElementById("itemSearch").value.trim();
    const kind = document.getElementById("itemKind").value;
    const offset = (itemPage - 1) * ITEM_PAGE_SIZE;
    const query = new URLSearchParams({ q: search, kind, role: "7", offset: String(offset), limit: String(ITEM_PAGE_SIZE) });
    const data = await fetchAPI(`/items?${query}`);
    if (request !== itemCatalogRequest || accountDetail?.uin !== uin || !document.getElementById("itemCatalog")) return;
    itemTotal = Number(data.total) || 0;
    itemKinds = data.kinds || itemKinds;
    itemCatalog = data.items || [];
    const pageCount = Math.max(1, Math.ceil(itemTotal / ITEM_PAGE_SIZE));
    if (itemPage > pageCount) {
        itemPage = pageCount;
        await loadItemCatalog();
        return;
    }
    const kindSelect = document.getElementById("itemKind");
    const selectedKind = kindSelect.value;
    kindSelect.innerHTML = '<option value="">全部分类</option>' + itemKinds.map(value => `<option value="${escapeAttribute(value)}">${escapeHtml(kindLabel(value))}</option>`).join("");
    kindSelect.value = selectedKind;
    document.getElementById("itemSummary").textContent = `找到 ${itemTotal} 项`;
    document.getElementById("itemPage").textContent = `第 ${itemPage} / ${pageCount} 页`;
    document.getElementById("itemPrev").disabled = itemPage <= 1;
    document.getElementById("itemNext").disabled = itemPage >= pageCount;
    renderItemCatalog(itemCatalog);
}

function renderItemCatalog(items) {
    const container = document.getElementById("itemCatalog");
    if (!container) return;
    const owned = new Map((accountDetail.profile.inventory || []).map(item => [item.id, item.quantity]));
    if (items.length === 0) {
        container.innerHTML = '<p class="empty-message">没有符合条件的道具。</p>';
        return;
    }
    container.innerHTML = items.slice(0, ITEM_PAGE_SIZE).map(item => `<article class="catalog-card">
        <div class="catalog-copy"><strong>${escapeHtml(item.name)}</strong><small>ID ${item.id} · ${escapeHtml(kindLabel(item.kind))}</small><span>${owned.has(item.id) ? `当前已有 ${owned.get(item.id)} 个` : "尚未拥有"}</span></div>
        <div class="catalog-action"><input type="number" min="1" max="99999" value="1" aria-label="添加数量"><select data-grant-period aria-label="${escapeAttribute(item.name)}发放期限">${gmItemPeriodOptions()}</select><button type="button" class="btn-primary" data-action="grant-item" data-item-id="${item.id}" data-name="${escapeAttribute(item.name)}">加入背包</button></div>
    </article>`).join("");
}

async function grantItem(button) {
    const itemID = Number(button.dataset.itemId);
    const quantity = Number(button.closest(".catalog-card").querySelector("input").value);
    if (!Number.isInteger(quantity) || quantity < 1 || quantity > 99999) {
        showToast("添加数量必须在 1 到 99999 之间", "error");
        return;
    }
    const existing = (accountDetail.profile.inventory || []).find(item => item.id === itemID)?.quantity || 0;
    if (existing + quantity > 99999) {
        showToast(`当前已有 ${existing} 个，添加后不能超过 99999`, "error");
        return;
    }
    const period = Number(button.closest(".catalog-card").querySelector("[data-grant-period]").value);
    await fetchAPI("/rewards", { method: "POST", body: JSON.stringify({ uins: [accountDetail.uin], items: [{ item_id: itemID, quantity, available_period: period }] }) });
    accountDetail = await fetchAPI(`/accounts/${accountDetail.uin}`);
    renderInventory();
    renderItemCatalog(itemCatalog);
    syncAccountSummary();
    showToast(`已添加 ${button.dataset.name} × ${quantity}`);
}

function syncAccountSummary() {
    if (!accountDetail) return;
    const account = accounts.find(candidate => candidate.uin === accountDetail.uin);
    if (!account) return;
    const profile = accountDetail.profile;
    account.nickname = profile.nickname;
    account.player_id = profile.player_id;
    account.gender = profile.gender;
    account.degree = profile.game_info.degree;
    account.points = profile.game_info.points;
    account.adventure_points = profile.game_info.extended_points;
    account.money = profile.game_info.money;
    account.inventory_count = (profile.inventory || []).length;
    renderAccounts();
}

function changeItemPage(nextPage) {
    const pageCount = Math.max(1, Math.ceil(itemTotal / ITEM_PAGE_SIZE));
    const target = Math.min(Math.max(1, nextPage), pageCount);
    if (target === itemPage) return;
    itemPage = target;
    loadItemCatalog().catch(console.error);
}

function changePetPage(nextPage) {
    const target = Math.max(1, Math.min(nextPage, Math.max(1, Math.ceil(petTotal / PET_PAGE_SIZE))));
    if (target === petPage) return;
    petPage = target;
    loadPetCatalog().catch(console.error);
}

async function loadPetCatalog() {
    if (!accountDetail || !document.getElementById("petCatalog")) return;
    const request = ++petCatalogRequest;
    const uin = accountDetail.uin;
    const query = new URLSearchParams({ role: "7", q: document.getElementById("petSearch").value.trim(), offset: String((petPage - 1) * PET_PAGE_SIZE), limit: String(PET_PAGE_SIZE) });
    const data = await fetchAPI(`/pets?${query}`);
    if (request !== petCatalogRequest || accountDetail?.uin !== uin || !document.getElementById("petCatalog")) return;
    petTotal = Number(data.total) || 0;
    const pages = Math.max(1, Math.ceil(petTotal / PET_PAGE_SIZE));
    if (petPage > pages) { petPage = pages; return loadPetCatalog(); }
    petCatalog = data.pets || [];
    for (const pet of petCatalog) if (pet.pet_type_id) petMetadata.set(pet.pet_type_id, pet);
    renderOwnedPets();
    renderPetCatalog();
}

function renderOwnedPets() {
    const container = document.getElementById("ownedPets");
    if (!container || !accountDetail) return;
    const pets = accountDetail.pets || [];
    const byType = petMetadata;
    if (pets.length === 0) {
        container.innerHTML = '<p class="empty-message">当前没有宠物。</p>';
        return;
    }
    container.innerHTML = pets.map(pet => {
        const detail = byType.get(pet.pet_type_id);
        const name = detail?.name || pet.name || `宠物 ${pet.pet_type_id}`;
        return `<article class="management-row">
            ${petImage(detail, name)}
            <div class="management-copy"><strong>${escapeHtml(name)}</strong><small>类型 ${pet.pet_type_id} · 实例 ${pet.pet_id} · Lv.${pet.level} · ${pet.state === 1 ? "携带中" : "未携带"}</small></div>
            <button type="button" class="btn-danger" data-action="remove-pet" data-pet-id="${pet.pet_id}">移除</button>
        </article>`;
    }).join("");
}

function renderPetCatalog() {
    const container = document.getElementById("petCatalog");
    if (!container) return;
    const owned = new Set((accountDetail.pets || []).map(pet => pet.pet_type_id));
    const filtered = petCatalog.slice(0, PET_PAGE_SIZE);
    const pages = Math.max(1, Math.ceil(petTotal / PET_PAGE_SIZE));
    renderRewardPagination("pet", petPage, pages);
    document.getElementById("petSummary").textContent = `找到 ${petTotal} 种宠物，每页最多 ${PET_PAGE_SIZE} 种`;
    if (filtered.length === 0) {
        container.innerHTML = '<p class="empty-message">没有符合条件的宠物。</p>';
        return;
    }
    container.innerHTML = filtered.map(pet => {
        const alreadyOwned = owned.has(pet.pet_type_id);
        const disabled = !pet.assignable || alreadyOwned;
        return `<article class="catalog-card">
            ${petImage(pet, pet.name)}
            <div class="catalog-copy"><strong>${escapeHtml(pet.name)}</strong><small>类型 ${pet.pet_type_id || "—"}${pet.card_item_id ? ` · 宠物卡 ${pet.card_item_id}` : ""}</small>${pet.description ? `<p>${escapeHtml(pet.description)}</p>` : ""}<span>${pet.resource_status === "complete" ? "模型资源完整" : "部分模型资源缺失"}</span></div>
            <button type="button" class="${disabled ? "btn-secondary" : "btn-primary"}" data-action="grant-pet" data-pet-type-id="${pet.pet_type_id || 0}" data-name="${escapeAttribute(pet.name)}" ${disabled ? "disabled" : ""}>${alreadyOwned ? "已拥有" : pet.assignable ? "生成宠物" : "不可生成"}</button>
        </article>`;
    }).join("");
}

async function grantPet(petTypeID, name) {
    accountDetail = await fetchAPI(`/accounts/${accountDetail.uin}/pets/${petTypeID}`, { method: "PUT" });
    renderOwnedPets();
    renderPetCatalog();
    showToast(`已生成宠物 ${name}，重新登录后生效`);
}

async function removePet(petID) {
    if (!confirm(`确定移除宠物实例 ${petID}？`)) return;
    accountDetail = await fetchAPI(`/accounts/${accountDetail.uin}/pet-instances/${petID}`, { method: "DELETE" });
    renderOwnedPets();
    renderPetCatalog();
    showToast(`宠物实例 ${petID} 已移除`);
}

async function resetPlayerCollections() {
    if (!accountDetail) return;
    const uin = accountDetail.uin;
    const nickname = accountDetail.profile.nickname;
    const codexScope = document.getElementById("resetCodexScope").value;
    const codexLabel = codexScope === "s" ? "S 级宠物图鉴（其他等级保留）" : "全部宠物图鉴";
    if (!confirm(`确定踢出 ${nickname}（${uin}）并清空背包、宠物栏和${codexLabel}？\n\n全部道具、装备和宠物将被移除，无法撤销。糖币、经验和人物资料保留。操作会记录清空日志。`)) return;
    const detail = await fetchAPI(`/accounts/${uin}/reset-collections`, {
        method: "POST", body: JSON.stringify({ confirm_uin: uin, codex_scope: codexScope })
    });
    // The operator may have opened another account while this request ran.
    if (accountDetail?.uin === uin) {
        accountDetail = detail;
        renderInventory();
        renderOwnedPets();
        renderItemCatalog(itemCatalog);
        renderPetCatalog();
        syncAccountSummary();
        document.getElementById("collectionResetHistory").open = true;
        await loadCollectionResetHistory().catch(console.error);
    }
    showToast(`账号 ${uin} 的背包、宠物栏和${codexLabel}已清空`);
}

async function loadCollectionResetHistory() {
    if (!accountDetail) return;
    const uin = accountDetail.uin;
    const data = await fetchAPI(`/accounts/${uin}/reset-collections`);
    if (accountDetail?.uin !== uin) return;
    document.getElementById("collectionResetLogs").innerHTML = (data.records || []).map(record => {
        const scope = record.codex_scope === "s" ? "S 级图鉴" : "全部图鉴";
        const result = record.status === "success" ? `成功：道具 ${record.inventory_kinds} 种，宠物 ${record.pet_count} 只，图鉴获得 ${record.codex_acquired} 种／激活 ${record.codex_activated} 种` : `失败：${record.error || "未清空"}`;
        return `<div class="management-row"><div class="management-copy"><strong>${escapeHtml(new Date(record.created_at).toLocaleString())} · ${escapeHtml(record.actor)} · ${scope}</strong><small>${escapeHtml(result)}</small></div></div>`;
    }).join("") || '<p class="field-help">暂无清空记录。</p>';
}

function itemImage(item, name) {
    if (!item?.has_image) return `<span class="asset-placeholder">${escapeHtml(String(item?.id || "道具"))}</span>`;
    return `<img class="asset-image" loading="lazy" decoding="async" src="${escapeAttribute(item.image_url)}" alt="${escapeAttribute(name)}">`;
}

function petImage(pet, name) {
    if (!pet?.has_image || !pet.image_url) return `<span class="asset-placeholder">宠</span>`;
    return `<img class="asset-image" loading="lazy" decoding="async" src="${escapeAttribute(pet.image_url)}" alt="${escapeAttribute(name)}">`;
}

function kindLabel(value) {
    return ({
        "pet-food": "宠物粮食", "pet-card": "宠物卡", "profile-decoration": "资料装饰",
        "avatar-cosmetic": "角色装扮", "pet-skill-book": "宠物技能书", "craft-recipe": "合成书",
        material: "材料", "forge-gem": "宝石", "inventory-consumable": "消耗品",
        "account-item": "账号物品", unknown: "未分类物品"
    })[value] || value;
}

async function deleteAccount(uin) {
    if (!confirm(`确定要删除 UIN ${uin} 的账号吗？在线账号不能删除。`)) return;
    try {
        await fetchAPI(`/accounts/${uin}`, { method: "DELETE" });
        showToast("账号已删除");
        await loadAccounts();
    } catch (error) {
        console.error("删除失败:", error);
    }
}

function closeModal() {
    document.getElementById("accountModal").close();
}

document.getElementById("accountModal")?.addEventListener("close", () => {
    ++itemCatalogRequest;
    ++petCatalogRequest;
    clearTimeout(catalogSearchTimer);
    clearTimeout(petSearchTimer);
    document.querySelector(".container").append(document.getElementById("toast"));
});

document.getElementById("createAccountBtn")?.addEventListener("click", () => {
    const modal = document.getElementById("accountModal");
    document.getElementById("modalTitle").textContent = "创建新账号";
    document.getElementById("modalBody").innerHTML = `
        <form id="createAccountForm">
            <div class="form-group"><label for="newUIN">UIN</label><input type="number" id="newUIN" min="1" max="4294967295" required placeholder="输入 UIN"></div>
            <div class="form-group"><label for="newNickname">昵称</label><input type="text" id="newNickname" maxlength="16" required placeholder="输入昵称"></div>
            <div class="form-group"><label for="newGender">性别</label><select id="newGender"><option value="0">女性</option><option value="1">男性</option></select></div>
            <div class="form-group"><label for="newPassword">密码</label><input type="password" id="newPassword" minlength="6" maxlength="16" pattern="[!-~]{6,16}" required placeholder="6–16 位字符"></div>
            <div class="modal-actions"><button id="cancelAccountCreate" type="button" class="btn-secondary">取消</button><button type="submit" class="btn-primary">创建</button></div>
        </form>`;
    document.getElementById("cancelAccountCreate").addEventListener("click", closeModal);
    document.getElementById("createAccountForm").addEventListener("submit", createAccount);
    modal.showModal();
});

async function createAccount(event) {
    event.preventDefault();
    const uin = Number(document.getElementById("newUIN").value);
    const password = document.getElementById("newPassword").value;
    const nickname = document.getElementById("newNickname").value.trim();
    const gender = Number(document.getElementById("newGender").value);
    try {
        const account = await fetchAPI("/accounts", { method: "POST", body: JSON.stringify({ uin, password, nickname, gender }) });
        showToast("账号创建成功");
        closeModal();
        document.getElementById("searchInput").value = String(account.uin);
        accountPage = 1;
        await loadAccounts();
    } catch (error) {
        console.error("创建失败:", error);
    }
}

document.getElementById("broadcastForm")?.addEventListener("submit", async event => {
    event.preventDefault();
    if (broadcastSending) return;
    const message = document.getElementById("broadcastMessage").value.trim();
    if (!message) {
        showToast("请输入通知内容", "error");
        return;
    }
    broadcastSending = true;
    const button = event.target.querySelector("button[type='submit']");
    button.disabled = true;
    try {
        await fetchAPI("/broadcast", { method: "POST", body: JSON.stringify({ message }) });
        showToast("全服系统公告已发送");
        document.getElementById("broadcastMessage").value = "";
        operationHistory.broadcast.page = 1;
        await loadOperationHistory("broadcast");
    } catch (error) {
        console.error("发送失败:", error);
    } finally {
        broadcastSending = false;
        button.disabled = false;
    }
});

function historyRewardDescription(details) {
    const parts = details.money ? [`糖币 ${Number(details.money).toLocaleString("zh-CN")}`] : [];
    for (const item of details.items || []) parts.push(`${item.name || "道具"}（${item.item_id}）× ${item.quantity}（${gmItemPeriodLabel(item.available_period)}）`);
    return parts.join("、");
}

async function loadOperationHistory(kind) {
    const state = operationHistory[kind];
    const requestID = ++state.request;
    const container = document.getElementById(`${kind}HistoryList`);
    try {
        const data = await fetchAPI(`/${kind}/history?page=${state.page}&page_size=20`, {}, { quiet: true });
        if (requestID !== state.request) return true;
        state.page = data.page;
        state.pages = Math.max(1, data.total_pages);
        document.getElementById(`${kind}HistoryCount`).textContent = `共 ${data.total_count} 条记录`;
        document.getElementById(`${kind}HistoryPage`).textContent = `第 ${state.page} / ${state.pages} 页`;
        document.getElementById(`${kind}HistoryPrev`).disabled = state.page <= 1;
        document.getElementById(`${kind}HistoryNext`).disabled = state.page >= state.pages;
        const scopes = { selected: "所选用户", online: "全体在线用户", all: "全部已注册账号（包含离线）", new_registration: "新注册奖励" };
        container.innerHTML = data.records.length ? data.records.map(record => {
            const details = record.details;
            const content = kind === "broadcast" ? details.message : `每人：${historyRewardDescription(details)}`;
            const recipients = kind === "rewards" ? `<p class="field-help">${escapeHtml(scopes[details.scope] || details.scope)} · 实际发放 ${Number(details.recipient_count)} 人</p><button type="button" class="btn-secondary" data-history-recipients="${record.id}" aria-expanded="false">查看账号名单</button><p class="history-recipients" hidden></p>` : "";
            return `<article class="user-card history-record"><div class="user-details">${escapeHtml(new Date(record.created_at).toLocaleString("zh-CN"))} · 操作账号：${escapeHtml(record.actor)} · #${record.id}</div><p class="history-content">${escapeHtml(content)}</p>${recipients}</article>`;
        }).join("") : '<p class="empty-message">暂无历史记录。</p>';
        container.querySelectorAll("[data-history-recipients]").forEach(button => button.addEventListener("click", async () => {
            const target = button.nextElementSibling;
            if (button.getAttribute("aria-expanded") === "true") {
                target.hidden = true;
                button.setAttribute("aria-expanded", "false");
                button.textContent = "查看账号名单";
                return;
            }
            button.disabled = true;
            try {
                if (!target.dataset.loaded) {
                    const record = await fetchAPI(`/${kind}/history?id=${button.dataset.historyRecipients}`);
                    target.textContent = `账号：${(record.uins || []).join("、")}`;
                    target.dataset.loaded = "true";
                }
                target.hidden = false;
                button.setAttribute("aria-expanded", "true");
                button.textContent = "收起账号名单";
            } catch (error) {
                console.error("加载账号名单失败:", error);
            } finally {
                button.disabled = false;
            }
        }));
        return true;
    } catch (error) {
        if (requestID !== state.request) return true;
        container.textContent = `历史加载失败：${error.message}，请点击刷新重试。`;
        console.error("加载历史失败:", error);
        return false;
    }
}

for (const kind of Object.keys(operationHistory)) {
    document.getElementById(`${kind}HistoryRefresh`).addEventListener("click", () => loadOperationHistory(kind));
    document.getElementById(`${kind}HistoryPrev`).addEventListener("click", () => {
        if (operationHistory[kind].page > 1) { operationHistory[kind].page--; loadOperationHistory(kind); }
    });
    document.getElementById(`${kind}HistoryNext`).addEventListener("click", () => {
        if (operationHistory[kind].page < operationHistory[kind].pages) { operationHistory[kind].page++; loadOperationHistory(kind); }
    });
}

async function loadPatrolActions() {
    const container = document.getElementById("patrolActions");
    if (!container) return;
    try {
        const data = await fetchAPI("/patrol/actions?limit=100");
        const actions = data.actions || [];
        if (actions.length === 0) {
            container.innerHTML = '<p class="empty-message">暂无巡查记录</p>';
            return;
        }
        container.innerHTML = actions.map(action => `
            <div class="user-card">
                <div class="user-info">
                    <div class="user-name">${escapeHtml(({ spectator_join: "旁观／事件订阅申请（未确认画面）", spectator_leave: "退出事件订阅", spectator_request: "旁观已授权，等待画面", spectator_frame_delivered: "旁观首帧已发送" })[action.action] || action.action)}</div>
                    <div class="user-details">执行人 ${action.actor_uin}（${escapeHtml(action.actor_authority)}） · 目标 ${action.target_uin || "—"} · 房间 ${action.room_id || "—"}</div>
                    <div class="user-details">${escapeHtml(action.reason)} · ${new Date(action.created_unix * 1000).toLocaleString()}</div>
                </div>
            </div>
        `).join("");
    } catch (error) {
        console.error("加载巡查记录失败:", error);
    }
}

document.getElementById("patrolAuthorityForm")?.addEventListener("submit", async event => {
    event.preventDefault();
    const uin = Number(document.getElementById("patrolUIN").value);
    const authority = document.getElementById("patrolAuthority").value;
    try {
        await fetchAPI("/patrol/authority", { method: "PUT", body: JSON.stringify({ uin, authority }) });
        showToast("巡查权限已保存");
        await loadPatrolActions();
    } catch (error) {
        console.error("保存巡查权限失败:", error);
    }
});

document.getElementById("refreshPatrolActions")?.addEventListener("click", loadPatrolActions);

async function loadSettings() {
    try {
        const [settings] = await Promise.all([fetchAPI("/settings"), loadCompetitiveRanks()]);
        document.getElementById("registrationMode").value = settings.registration_mode;
        document.getElementById("registrationMessage").value = settings.client_registration_disabled_message || "当前未开放自主注册";
        document.getElementById("registrationDirectMessage").value = settings.registration_direct_message || "注册成功";
        document.getElementById("registrationApprovalMessage").value = settings.registration_approval_message || "注册申请已提交，请等待 GM 审批";
        updateRegistrationPromptFields();
        document.getElementById("registrationIPLimit").value = settings.registration_ip_limit || 1;
        const initial = settings.registration_initial;
        document.getElementById("initialDegree").innerHTML = rankOptions(initial.degree);
        for (const [id, value] of [
            ["initialPoints", initial.points], ["initialAdventurePoints", initial.adventure_points], ["initialMoney", initial.money],
            ["initialWins", initial.wins], ["initialLosses", initial.losses], ["initialDraws", initial.draws]
        ]) document.getElementById(id).value = value;
        for (const [id, level] of [["initialBunModeLevel", initial.bun_mode_level], ["initialMatchModeLevel", initial.match_mode_level], ["initialHeroModeLevel", initial.hero_mode_level]]) {
            document.getElementById(id).innerHTML = Array.from({ length: 7 }, (_, index) => `<option value="${index + 1}" ${index + 1 === level ? "selected" : ""}>Lv.${index + 1}</option>`).join("");
        }
        document.getElementById("initialIdentity").innerHTML = identityOptions(initial.identity);
        updateRankPointBounds("initialDegree", "initialPoints", false);
    } catch (error) {
        console.error("加载设置失败:", error);
    }
}

async function loadGameSettings() {
    loadMoneyRewards();
    try {
        const settings = await fetchAPI("/settings");
        document.getElementById("experienceMultiplier").value = settings.experience_multiplier;
        document.getElementById("competitiveExperienceExtra").value = settings.competitive_experience_extra ?? 0;
        document.getElementById("adventureExperienceExtra").value = settings.adventure_experience_extra ?? ((settings.courage_experience_multiplier ?? 1) - 1);
        document.getElementById("competitiveBossSmallPointCap").value = settings.competitive_boss_small_point_cap;
        document.getElementById("competitiveBossLargePointCap").value = settings.competitive_boss_large_point_cap;
        document.getElementById("competitiveOrdinaryPointCap").value = settings.competitive_ordinary_point_cap;
        document.getElementById("competitiveDailyPointCap").value = settings.competitive_daily_point_cap;
        document.getElementById("competitiveDailyExperienceBase").value = settings.competitive_daily_experience_base;
        updateDailyExperienceLimit();
        await loadDailyRotation();
    } catch (error) {
        console.error("加载游戏设置失败:", error);
    }
}

function updateDailyExperienceLimit() {
    const base = Number(document.getElementById("competitiveDailyExperienceBase").value);
    const multiplier = Number(document.getElementById("experienceMultiplier").value);
    const extra = Number(document.getElementById("competitiveExperienceExtra").value);
    const label = document.getElementById("competitiveDailyExperienceLimit");
    if (!Number.isFinite(base) || !Number.isFinite(multiplier) || !Number.isFinite(extra) ||
        !Number.isInteger(base) || base < 10 || base > 10000000 || multiplier < 0.1 || multiplier > 100 || extra < -0.9 || extra > 100) {
        label.textContent = "请填写有效的每日基数、额外倍率和旧奖励倍率";
        return;
    }
    const limit = Math.min(4294967295, Math.floor(base * Math.round(multiplier * 100) / 100) * 2);
    const selected = base * 2;
    label.textContent = `普通非Boss日上限：${base.toLocaleString("zh-CN")}；今日模式独立日上限：${selected.toLocaleString("zh-CN")}（含Boss）；非今日Boss等旧奖励：${limit.toLocaleString("zh-CN")}`;
}

document.getElementById("competitiveDailyExperienceBase")?.addEventListener("input", updateDailyExperienceLimit);
document.getElementById("experienceMultiplier")?.addEventListener("input", updateDailyExperienceLimit);
document.getElementById("competitiveExperienceExtra")?.addEventListener("input", updateDailyExperienceLimit);
let tomorrowRotationDay = null;
let dailyRotationRequest = 0;
let dailyRotationSaving = false;
const dailyCompetitiveNames = {1:"普通竞技",2:"踢泡泡",3:"抢包子",4:"比武模式",5:"夺宝",6:"英雄传说",7:"机械世界",8:"推箱子",13:"坦克"};
const dailyAdventureNames = {12:"永冬之巅",6:"迷之沙漠",3:"机械王国",2:"魔法王国2",4:"黑龙王国",13:"迷失森林"};

function renderDailyRotation(state) {
    tomorrowRotationDay = state.tomorrow;
    document.getElementById("todayRotationSummary").textContent = `${state.day} 今日竞技：${dailyCompetitiveNames[state.competitive_mode]}（经验×2）；探险：${dailyAdventureNames[state.adventure_route]}（勇气×2）`;
    document.getElementById("tomorrowRotationDate").textContent = `明日预设：${state.tomorrow}，北京时间00:00生效`;
    document.getElementById("tomorrowCompetitiveMode").value = state.tomorrow_competitive_mode;
    document.getElementById("tomorrowAdventureRoute").value = state.tomorrow_adventure_route;
}

async function loadDailyRotation() {
    if (dailyRotationSaving) return;
    const request = ++dailyRotationRequest;
    try {
        const state = await fetchAPI("/daily-rotation");
        if (request === dailyRotationRequest) renderDailyRotation(state);
    }
    catch (error) {
        if (request !== dailyRotationRequest) return;
        tomorrowRotationDay = null;
        document.getElementById("todayRotationSummary").textContent = "每日模式读取失败，请刷新后再保存预设";
    }
}

document.getElementById("refreshDailyRotation")?.addEventListener("click", loadDailyRotation);
document.getElementById("saveTomorrowRotation")?.addEventListener("click", async event => {
    if (dailyRotationSaving) return;
    if (!tomorrowRotationDay) { showToast("请先刷新每日模式", "error"); return; }
    const button = event.currentTarget;
    dailyRotationSaving = true;
    ++dailyRotationRequest;
    button.disabled = true;
    document.getElementById("refreshDailyRotation").disabled = true;
    try {
        renderDailyRotation(await fetchAPI("/daily-rotation", {method:"PUT",body:JSON.stringify({
            day:tomorrowRotationDay,
            competitive_mode:Number(document.getElementById("tomorrowCompetitiveMode").value),
            adventure_route:Number(document.getElementById("tomorrowAdventureRoute").value)
        })}));
        showToast("明日预设已保存；今天保持不变");
    } catch (error) {
        document.getElementById("tomorrowRotationDate").textContent = "明日预设未确认保存，请刷新后重试";
    } finally {
        dailyRotationSaving = false;
        button.disabled = false;
        document.getElementById("refreshDailyRotation").disabled = false;
    }
});

document.getElementById("gameSettingsForm")?.addEventListener("submit", async event => {
    event.preventDefault();
    try {
        await fetchAPI("/settings", {
            method: "PUT",
            body: JSON.stringify({
                experience_multiplier: Number(document.getElementById("experienceMultiplier").value),
                competitive_experience_extra: Number(document.getElementById("competitiveExperienceExtra").value),
                adventure_experience_extra: Number(document.getElementById("adventureExperienceExtra").value),
                competitive_boss_small_point_cap: Number(document.getElementById("competitiveBossSmallPointCap").value),
                competitive_boss_large_point_cap: Number(document.getElementById("competitiveBossLargePointCap").value),
                competitive_ordinary_point_cap: Number(document.getElementById("competitiveOrdinaryPointCap").value),
                competitive_daily_point_cap: Number(document.getElementById("competitiveDailyPointCap").value),
                competitive_daily_experience_base: Number(document.getElementById("competitiveDailyExperienceBase").value)
            })
        });
        showToast("游戏设置已保存；竞技新值从下一局生效");
    } catch (error) {
        console.error("保存游戏设置失败:", error);
    }
});

function updateRegistrationPromptFields() {
    const selectedMode = document.getElementById("registrationMode").value;
    document.querySelectorAll("[data-registration-prompt]").forEach(field => {
        const active = field.dataset.registrationPrompt === selectedMode;
        field.hidden = !active;
        field.querySelector("textarea").required = active;
    });
}

document.getElementById("registrationMode")?.addEventListener("change", updateRegistrationPromptFields);

document.getElementById("settingsForm")?.addEventListener("submit", async event => {
    event.preventDefault();
    const registrationMode = document.getElementById("registrationMode").value;
    const registrationMessage = document.getElementById("registrationMessage").value.trim();
    try {
        await fetchAPI("/settings", {
            method: "PUT",
            body: JSON.stringify({
                registration_mode: registrationMode,
                client_registration_disabled_message: registrationMessage,
                registration_direct_message: document.getElementById("registrationDirectMessage").value.trim(),
                registration_approval_message: document.getElementById("registrationApprovalMessage").value.trim(),
                registration_ip_limit: Number(document.getElementById("registrationIPLimit").value),
                registration_initial: {
                    degree: Number(document.getElementById("initialDegree").value),
                    points: Number(document.getElementById("initialPoints").value),
                    adventure_points: Number(document.getElementById("initialAdventurePoints").value),
                    money: Number(document.getElementById("initialMoney").value),
                    wins: Number(document.getElementById("initialWins").value),
                    losses: Number(document.getElementById("initialLosses").value),
                    draws: Number(document.getElementById("initialDraws").value),
                    bun_mode_level: Number(document.getElementById("initialBunModeLevel").value),
                    match_mode_level: Number(document.getElementById("initialMatchModeLevel").value),
                    hero_mode_level: Number(document.getElementById("initialHeroModeLevel").value),
                    identity: Number(document.getElementById("initialIdentity").value)
                }
            })
        });
        showToast("设置已保存");
    } catch (error) {
        console.error("保存设置失败:", error);
    }
});

document.getElementById("initialDegree")?.addEventListener("change", () => updateRankPointBounds("initialDegree", "initialPoints", true));

async function loadRegistrations() {
    try {
        const data = await fetchAPI("/registrations");
        const container = document.getElementById("registrationRequests");
        container.replaceChildren();
        if (!data.requests?.length) { container.textContent = "暂无待审批申请"; return; }
        const table = document.createElement("table");
        table.className = "registration-table";
        const head = document.createElement("thead");
        const headingRow = document.createElement("tr");
        for (const title of ["账号 ID", "昵称", "注册 IP", "申请时间（北京时间）", "操作"]) {
            const th = document.createElement("th");
            th.scope = "col";
            th.textContent = title;
            headingRow.append(th);
        }
        head.append(headingRow);
        table.append(head);
        const body = document.createElement("tbody");
        for (const request of data.requests) {
            const row = document.createElement("tr");
            for (const value of [request.uin, request.nickname, request.ip]) {
                const cell = document.createElement("td");
                cell.textContent = value ?? "—";
                row.append(cell);
            }
            const timeCell = document.createElement("td");
            const timestamp = request.created_utc;
            const date = new Date(timestamp && !/[zZ]|[+-]\d{2}:?\d{2}$/.test(timestamp) ? `${timestamp}Z` : timestamp);
            timeCell.textContent = Number.isNaN(date.getTime()) ? (timestamp || "—") : new Intl.DateTimeFormat("zh-CN", {
                timeZone: "Asia/Shanghai", year: "numeric", month: "2-digit", day: "2-digit",
                hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23"
            }).format(date);
            row.append(timeCell);
            const actionCell = document.createElement("td");
            actionCell.className = "registration-actions";
            for (const [action, label] of [["approve", "通过"], ["reject", "拒绝"]]) {
                const button = document.createElement("button");
                button.type = "button";
                button.className = action === "approve" ? "btn-primary" : "btn-secondary";
                button.textContent = label;
                button.addEventListener("click", async () => {
                    button.disabled = true;
                    try { await fetchAPI(`/registrations/${request.uin}/${action}`, { method: "POST" }); showToast(`已${label}申请`); await loadRegistrations(); }
                    catch (error) { button.disabled = false; }
                });
                actionCell.append(button);
            }
            row.append(actionCell);
            body.append(row);
        }
        table.append(body);
        const wrapper = document.createElement("div");
        wrapper.className = "registration-table-wrap";
        wrapper.append(table);
        container.append(wrapper);
    } catch (error) { console.error("加载注册申请失败:", error); }
}

document.getElementById("refreshRegistrations")?.addEventListener("click", loadRegistrations);

document.getElementById("searchInput")?.addEventListener("input", () => {
    clearTimeout(accountSearchTimer);
    accountSearchTimer = setTimeout(() => {
        accountPage = 1;
        loadAccounts();
    }, 250);
});

document.getElementById("onlineSearch")?.addEventListener("input", () => {
    clearTimeout(onlineSearchTimer);
    onlineSearchTimer = setTimeout(() => {
        onlinePage = 1;
        loadOnlineUsers();
    }, 250);
});

document.getElementById("accountPrev")?.addEventListener("click", () => {
    if (accountPage > 1) {
        accountPage--;
        loadAccounts();
    }
});

document.getElementById("accountNext")?.addEventListener("click", () => {
    if (accountPage < accountTotalPages) {
        accountPage++;
        loadAccounts();
    }
});

document.getElementById("refreshBtn")?.addEventListener("click", () => loadTabData(currentTab));
document.getElementById("closeModal")?.addEventListener("click", closeModal);
document.getElementById("modalBody")?.addEventListener("click", handleAccountModalAction);

function escapeHtml(text) {
    const div = document.createElement("div");
    div.textContent = String(text ?? "");
    return div.innerHTML;
}

function escapeAttribute(text) {
    return escapeHtml(text).replaceAll('"', "&quot;").replaceAll("'", "&#39;");
}

// ---- 处罚名单（禁言 / 拉黑） ----
// 与游戏内「/禁言」「/拉黑」共用同一份存档，所以这里读到的就是玩家实际承受的处罚。

document.getElementById("showPermanentPenalties").addEventListener("change", loadPenalties);

async function loadPenalties() {
    try {
        const data = await fetchAPI(document.getElementById("showPermanentPenalties").checked ? "/penalties" : "/penalties?exclude_permanent=1");
        renderPenalties(data.entries || []);
    } catch (error) {
        console.error("加载处罚名单失败:", error);
    }
}

function renderPenalties(entries) {
    const hiddenUINs = new Set(entries.filter(entry => entry.kind === "ban" && entry.permanent).map(entry => entry.uin));
    penalties = document.getElementById("showPermanentPenalties").checked ? entries : entries.filter(entry => !hiddenUINs.has(entry.uin));
    entries = penalties;
    const container = document.getElementById("penaltyList");
    if (!container) return;
    if (entries.length === 0) {
        container.innerHTML = '<p class="empty-message">当前没有生效中的禁言或封号处罚。</p>';
        return;
    }
    container.innerHTML = entries.map(entry => {
        const banned = entry.kind === "ban";
        const remaining = entry.permanent ? "永久" : (entry.remaining || "即将到期");
        const reason = entry.reason ? `<span>原因：${escapeHtml(entry.reason)}</span>` : "";
        return `
            <div class="penalty-card ${banned ? "ban" : "mute"}">
                <div class="penalty-info">
                    <div class="penalty-line">
                        <strong>${escapeHtml(entry.nickname || "UIN " + entry.uin)}</strong>
                        <span class="penalty-badge">${banned ? "封号" : "禁言"}</span>
                        <span class="${entry.online ? "status-online" : "status-offline"}">${entry.online ? "在线" : "离线"}</span>
                    </div>
                    <div class="penalty-meta">
                        <span>UIN: ${entry.uin}</span>
                        <span>${banned ? "禁止登陆剩余" : "禁言剩余"} <b>${escapeHtml(remaining)}</b></span>
                        ${reason}
                    </div>
                </div>
                <div class="action-buttons">
                    <button type="button" class="btn-secondary" data-penalty-action="edit" data-uin="${entry.uin}" data-kind="${escapeAttribute(entry.kind)}">编辑</button>
                    <button type="button" class="btn-danger" data-penalty-action="lift" data-uin="${entry.uin}" data-kind="${escapeAttribute(entry.kind)}">解除</button>
                </div>
            </div>`;
    }).join("");
    container.querySelectorAll("[data-penalty-action='edit']").forEach(button => {
        button.addEventListener("click", () => {
            const entry = findPenalty(Number(button.dataset.uin), button.dataset.kind);
            if (entry) openPenaltyEditor(entry);
        });
    });
    container.querySelectorAll("[data-penalty-action='lift']").forEach(button => {
        button.addEventListener("click", () => liftPenalty(Number(button.dataset.uin), button.dataset.kind));
    });
}

function findPenalty(uin, kind) {
    return penalties.find(entry => entry.uin === uin && entry.kind === kind) || null;
}

// 编辑处罚：改剩余时长、改成永久、改原因。面板上限比游戏内命令宽（服主本人），
// 禁言和拉黑都支持永久。
function openPenaltyEditor(entry) {
    const banned = entry.kind === "ban";
    const maximum = banned ? 3650 : 9999;
    pendingPenalty = entry;
    document.getElementById("penaltyModalTitle").textContent = banned ? "封号（禁止登录）" : "禁言（关闭聊天）";
    document.getElementById("penaltyTarget").textContent = `${entry.nickname || "未命名"} · UIN ${entry.uin}`;
    document.getElementById("penaltyDurationLabel").textContent = banned ? `剩余时长（天，1–${maximum}）` : `剩余时长（小时，1–${maximum}）`;
    const duration = document.getElementById("penaltyDuration");
    duration.max = String(maximum);
    duration.value = String(suggestedPenaltyDuration(entry, banned));
    document.getElementById("penaltyPermanent").checked = Boolean(entry.permanent);
    document.getElementById("penaltyReason").value = entry.reason || "";
    document.getElementById("penaltyHint").textContent = banned
        ? "保存后立即断开该账号的游戏和商城连接，阻止重新登录。勾选永久表示不自动到期。"
        : "保存后被禁言者立刻无法发言（大厅/房间/私聊/喇叭），在线状态无需重新登录即生效。";
    syncPenaltyDurationState();
    document.getElementById("penaltyModal").showModal();
}

// 预填当前剩余时长（向上取整），永久处罚保留上一次的数字输入。
function suggestedPenaltyDuration(entry, banned) {
    if (entry.permanent || !entry.until) return banned ? 7 : 12;
    const unit = banned ? 86400 : 3600;
    const remaining = entry.until - Math.floor(Date.now() / 1000);
    if (remaining <= 0) return 1;
    return Math.max(1, Math.ceil(remaining / unit));
}

function syncPenaltyDurationState() {
    document.getElementById("penaltyDuration").disabled = document.getElementById("penaltyPermanent").checked;
}

function closePenaltyModal() {
    document.getElementById("penaltyModal")?.close();
    pendingPenalty = null;
}

async function savePenalty(event) {
    event.preventDefault();
    const entry = pendingPenalty;
    if (!entry) return;
    const banned = entry.kind === "ban";
    const permanent = document.getElementById("penaltyPermanent").checked;
    const duration = Number(document.getElementById("penaltyDuration").value);
    if (!permanent && (!Number.isInteger(duration) || duration < 1)) {
        showToast("请输入有效的时长", "error");
        return;
    }
    const payload = { uin: entry.uin, kind: entry.kind, permanent, reason: document.getElementById("penaltyReason").value.trim() };
    if (banned) payload.days = duration;
    else payload.hours = duration;
    try {
        const result = await fetchAPI("/penalties", { method: "PUT", body: JSON.stringify(payload) });
        closePenaltyModal();
        showToast(`已保存 ${entry.nickname || "UIN " + entry.uin} 的${banned ? "封号" : "禁言"}处罚${banned ? `，断开 ${result.kicked || 0} 个连接` : ""}`);
        identitySelectedAccounts.delete(entry.uin);
        rewardSelectedUsers.delete(entry.uin);
        await Promise.all([loadPenalties(), loadOnlineUsers(), loadAccounts()]);
    } catch (error) {
        console.error("保存处罚失败:", error);
    }
}

async function liftPenalty(uin, kind) {
    const label = kind === "ban" ? "封号" : "禁言";
    if (!confirm(`确定解除 UIN ${uin} 的${label}处罚吗？`)) return;
    try {
        await fetchAPI("/penalties", { method: "DELETE", body: JSON.stringify({ uin, kind }) });
        showToast(`已解除 UIN ${uin} 的${label}处罚`);
        await loadPenalties();
    } catch (error) {
        console.error("解除处罚失败:", error);
    }
}

async function loadIPBans() {
    try {
        ipBans = (await fetchAPI("/ip-bans")).entries || [];
        const container = document.getElementById("ipBanList");
        container.innerHTML = ipBans.length ? ipBans.map((entry, index) => `
            <div class="penalty-card ban">
                <div class="penalty-info"><strong>${escapeHtml(entry.ip)}</strong>
                    <div class="penalty-meta"><span>${entry.permanent ? "永久" : "到期：" + escapeHtml(new Date(entry.until * 1000).toLocaleString())}</span><span>${escapeHtml(entry.reason || "未填写原因")}</span></div>
                </div>
                <div class="action-buttons"><button type="button" class="btn-secondary" data-ip-edit="${index}">编辑</button><button type="button" class="btn-danger" data-ip-lift="${index}">解封 IP</button></div>
            </div>`).join("") : '<p class="empty-message">当前没有生效中的 IP 封禁。</p>';
        container.querySelectorAll("[data-ip-edit]").forEach(button => button.addEventListener("click", () => fillIPBan(ipBans[Number(button.dataset.ipEdit)])));
        container.querySelectorAll("[data-ip-lift]").forEach(button => button.addEventListener("click", () => liftIPBan(ipBans[Number(button.dataset.ipLift)].ip)));
    } catch (error) { console.error("加载 IP 封禁失败:", error); }
}

function fillIPBan(entry) {
    document.getElementById("ipBanAddress").value = entry.ip;
    document.getElementById("ipBanPermanent").checked = Boolean(entry.permanent);
    document.getElementById("ipBanDays").value = suggestedPenaltyDuration(entry, true);
    document.getElementById("ipBanReason").value = entry.reason || "";
    syncIPBanDuration();
    document.getElementById("ipBanAddress").focus();
}

function syncIPBanDuration() {
    document.getElementById("ipBanDays").disabled = document.getElementById("ipBanPermanent").checked;
}

async function saveIPBan(event) {
    event.preventDefault();
    const ip = document.getElementById("ipBanAddress").value.trim();
    const permanent = document.getElementById("ipBanPermanent").checked;
    const days = Number(document.getElementById("ipBanDays").value);
    if (!permanent && (!Number.isInteger(days) || days < 1 || days > 3650)) { showToast("请输入 1–3650 天", "error"); return; }
    if (!confirm(`确定封禁 ${ip} ${permanent ? "永久" : days + " 天"}？该 IP 下所有玩家都会被断开。`)) return;
    try {
        const result = await fetchAPI("/ip-bans", { method: "PUT", body: JSON.stringify({ ip, permanent, days, reason: document.getElementById("ipBanReason").value.trim() }) });
        document.getElementById("ipBanAddress").value = result.entry.ip;
        showToast(`已封禁 IP ${result.entry.ip}，断开 ${result.kicked || 0} 个连接`);
        await Promise.all([loadIPBans(), loadOnlineUsers()]);
    } catch (error) { console.error("封禁 IP 失败:", error); }
}

async function liftIPBan(ip) {
    if (!confirm(`确定解除 IP ${ip} 的封禁？`)) return;
    try {
        await fetchAPI("/ip-bans", { method: "DELETE", body: JSON.stringify({ ip }) });
        showToast(`已解封 IP ${ip}`);
        await loadIPBans();
    } catch (error) { console.error("解封 IP 失败:", error); }
}

async function loadPlayerRankings() {
    try {
        playerRankings = await fetchAPI("/rankings");
        renderPlayerRankings();
    } catch (error) { console.error("加载排行榜失败:", error); }
}

function renderPlayerRankings() {
    if (!playerRankings) return;
    const kind = document.getElementById("rankingKind").value;
    const adventure = kind === "adventure";
    const hourly = kind === "hourly_points" || kind === "hourly_courage";
    const hourSelect = document.getElementById("rankingHour");
    const previousHour = hourSelect.value;
    const hours = playerRankings.hourly || [];
    const formatHour = value => new Intl.DateTimeFormat("zh-CN", { timeZone: "Asia/Shanghai", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(new Date(value));
    hourSelect.innerHTML = Array.from(hours).reverse().map(hour => `<option value="${escapeAttribute(hour.start_utc)}">${escapeHtml(formatHour(hour.start_utc))} ～ ${escapeHtml(formatHour(hour.end_utc))}</option>`).join("");
    if (hours.some(hour => hour.start_utc === previousHour)) hourSelect.value = previousHour;
    document.getElementById("rankingHourGroup").hidden = !hourly;
    const hour = hours.find(entry => entry.start_utc === hourSelect.value);
    const entries = hourly ? (hour?.[kind === "hourly_points" ? "points" : "courage"] || []) : (playerRankings[kind] || []);
    document.getElementById("rankingDate").textContent = hourly && hour
        ? `时段：${formatHour(hour.start_utc)} ～ ${formatHour(hour.end_utc)} · 北京时间 · 前 ${playerRankings.limit} 名`
        : `昨日：${playerRankings.date} · 北京时间 · 前 ${playerRankings.limit} 名`;
    document.getElementById("rankingHistory").textContent = (hourly ? playerRankings.recent_history_note : playerRankings.history_note) || "";
    const incomplete = hourly ? !hour?.history_available : !adventure && !playerRankings.history_available;
    const history = incomplete ? `<p class="empty-message">${hourly ? "该时段记录不完整" : "昨日记录未覆盖完整一天"}，当前仅展示已记录的数据。</p>` : "";
    const valueTitle = hourly ? (kind === "hourly_points" ? "本小时基础积分" : "本小时基础勇气") : adventure ? "探险等级" : kind === "yesterday_points" ? "昨日积分增加" : "昨日勇气增加";
    const entryValue = entry => adventure ? `Lv.${entry.adventure_level}` : hourly
        ? `${Number(entry.change) > 0 ? "+" : ""}${Number(entry.change || 0).toLocaleString()}` : Number(entry.increase).toLocaleString();
    const table = entries.length ? `<table class="registration-table"><thead><tr><th>排名</th><th>账号</th><th>昵称</th><th>${valueTitle}</th>${adventure ? "<th>勇气值</th>" : ""}</tr></thead><tbody>${entries.map(entry => `<tr><td>${entry.rank}</td><td><button type="button" class="ranking-account-link" data-ranking-account="${entry.uin}" aria-label="管理账号 ${entry.uin}">${entry.uin}</button></td><td><button type="button" class="ranking-account-link" data-ranking-account="${entry.uin}" aria-label="管理 ${escapeAttribute(entry.nickname || "未命名")}（${entry.uin}）">${escapeHtml(entry.nickname || "未命名")}</button></td><td>${entryValue(entry)}</td>${adventure ? `<td>${Number(entry.adventure_points).toLocaleString()}</td>` : ""}</tr>`).join("")}</tbody></table>` : '<p class="empty-message">暂无符合条件的排名记录。</p>';
    document.getElementById("rankingList").innerHTML = history + table;
    document.querySelectorAll("[data-ranking-account]").forEach(button => button.addEventListener("click", async () => {
        button.disabled = true;
        try { await viewAccount(Number(button.dataset.rankingAccount)); }
        finally { button.disabled = false; }
    }));
}

document.getElementById("newPenaltyForm")?.addEventListener("submit", event => {
    event.preventDefault();
    const uin = Number(document.getElementById("newPenaltyUIN").value);
    if (!Number.isInteger(uin) || uin < 1 || uin > 4294967295) { showToast("请输入有效 UIN", "error"); return; }
    const kind = document.getElementById("newPenaltyKind").value;
    openPenaltyEditor(findPenalty(uin, kind) || { uin, kind, permanent: kind === "ban" });
});
document.getElementById("ipBanForm")?.addEventListener("submit", saveIPBan);
document.getElementById("ipBanPermanent")?.addEventListener("change", syncIPBanDuration);
document.getElementById("refreshIPBans")?.addEventListener("click", loadIPBans);
document.getElementById("rankingKind")?.addEventListener("change", renderPlayerRankings);
document.getElementById("rankingHour")?.addEventListener("change", renderPlayerRankings);
document.getElementById("refreshRankings")?.addEventListener("click", loadPlayerRankings);
document.getElementById("refreshPenalties")?.addEventListener("click", loadPenalties);
document.getElementById("penaltyForm")?.addEventListener("submit", savePenalty);
document.getElementById("penaltyPermanent")?.addEventListener("change", syncPenaltyDurationState);
document.getElementById("cancelPenalty")?.addEventListener("click", closePenaltyModal);
document.getElementById("closePenaltyModal")?.addEventListener("click", closePenaltyModal);

document.getElementById("rewardForm").addEventListener("submit", sendReward);
document.getElementById("rewardMoney").addEventListener("input", updateRewardSummary);
document.getElementById("rewardScope").addEventListener("change", renderRewardSelection);
document.getElementById("addRewardItem").addEventListener("click", () => {
    if (rewardSending) return;
    document.getElementById("rewardItemModal").showModal();
    document.getElementById("rewardItemSearch").focus();
});
for (const id of ["closeRewardItemModal", "finishRewardItemSelection"]) {
    document.getElementById(id).addEventListener("click", () => document.getElementById("rewardItemModal").close());
}
document.getElementById("clearRewardUsers").addEventListener("click", () => {
    rewardSelectedUsers.clear();
    renderRewardUsers();
    renderRewardSelection();
});

document.getElementById("accountSelectPage").addEventListener("change", event => {
    if (identityBatchSending) return;
    for (const account of accounts) {
        if (event.target.checked) {
            if (!identitySelectedAccounts.has(account.uin) && identitySelectedAccounts.size >= 100) {
                showToast("最多选择 100 个账号", "error");
                break;
            }
            identitySelectedAccounts.set(account.uin, account);
        } else {
            identitySelectedAccounts.delete(account.uin);
        }
    }
    renderAccounts();
});
document.getElementById("clearIdentitySelection").addEventListener("click", () => {
    if (identityBatchSending) return;
    identitySelectedAccounts.clear();
    renderAccounts();
});
document.getElementById("accountIdentityFilter").addEventListener("change", () => { accountPage = 1; loadAccounts(); });
document.getElementById("editIdentityBatch").addEventListener("click", openIdentityBatchEditor);
document.getElementById("identityBatchTarget").addEventListener("change", renderIdentityBatchPreview);
document.getElementById("identityBatchForm").addEventListener("submit", saveIdentityBatch);
document.getElementById("closeIdentityBatchModal").addEventListener("click", closeIdentityBatchModal);
document.getElementById("cancelIdentityBatch").addEventListener("click", closeIdentityBatchModal);
document.getElementById("identityBatchModal").addEventListener("cancel", event => { if (identityBatchSending) event.preventDefault(); });
document.getElementById("rewardUserSearch").addEventListener("input", () => {
    clearTimeout(rewardUserSearchTimer);
    rewardUserRequest++;
    rewardUserSearchTimer = setTimeout(() => { rewardUserPage = 1; loadRewardUsers(); }, 250);
});
document.getElementById("rewardItemSearch").addEventListener("input", () => {
    clearTimeout(rewardItemSearchTimer);
    rewardItemRequest++;
    rewardItemSearchTimer = setTimeout(() => { rewardItemPage = 1; loadRewardCatalog(); }, 250);
});
document.getElementById("rewardItemKind").addEventListener("change", () => { rewardItemPage = 1; loadRewardCatalog(); });
document.getElementById("rewardUserPrev").addEventListener("click", () => { if (rewardUserPage > 1) { rewardUserPage--; loadRewardUsers(); } });
document.getElementById("rewardUserNext").addEventListener("click", () => { if (rewardUserPage < rewardUserPages) { rewardUserPage++; loadRewardUsers(); } });
document.getElementById("rewardItemPrev").addEventListener("click", () => { if (rewardItemPage > 1) { rewardItemPage--; loadRewardCatalog(); } });
document.getElementById("rewardItemNext").addEventListener("click", () => { if (rewardItemPage < rewardItemPages) { rewardItemPage++; loadRewardCatalog(); } });

document.addEventListener("DOMContentLoaded", () => {
    initTabs();
    renderRewardItems();
    const selected = Array.from(document.querySelectorAll(".tab-btn[data-tab]")).find(button => "#" + button.dataset.tab === location.hash);
    if (selected) selected.click();
    else loadOnlineUsers();
    document.getElementById("onlinePrev").addEventListener("click", () => {
        if (onlinePage > 1) { onlinePage--; loadOnlineUsers(); }
    });
    document.getElementById("onlineNext").addEventListener("click", () => {
        if (onlinePage < onlineTotalPages) { onlinePage++; loadOnlineUsers(); }
    });
    document.addEventListener("visibilitychange", () => {
        if (!document.hidden && currentTab === "online") loadOnlineUsers();
    });
    setInterval(() => {
        if (!document.hidden && currentTab === "online") loadOnlineUsers(true);
    }, 5000);
});


const moneyRouteNames = {1:"魔法王国1",2:"魔法王国2",3:"机械王国",4:"黑龙王国",5:"迷之森林",6:"迷之沙漠",7:"迷之底",8:"风暴海湾",9:"极昼平原",10:"怒风峡谷",11:"守望山麓",12:"永冬之巅",13:"迷失森林"};
const moneyFields = [
    ["competitive.daily_limit","竞技与BOSS每日上限",1000000000],
    ["adventure_daily_limit","探险每日上限",1000000000],
    ["competitive.boss_round_limit","竞技BOSS每人单局上限",100000],
    ["adventure_round_limit","探险每人单局上限",100000],
    ["competitive.win","普通竞技胜利基础糖币",100000],
    ["competitive.loss","普通竞技失败基础糖币",100000],
    ["competitive.draw","普通竞技平局基础糖币",100000],
    ["competitive.featured_per_human","今日模式胜利额外糖币（乘开局真人数）",100000]
];
let moneyRewardState = null;
let moneyRewardLoading = 0;
let moneyRewardSaving = false;
function renderMoneyRewards(config, readOnly=false) {
    const limits=document.getElementById("moneyRewardLimits"), routes=document.getElementById("moneyRewardRoutes");
    limits.replaceChildren();routes.replaceChildren();
    for(const [key,title,max] of moneyFields){
        const group=document.createElement("div");group.className="form-group";
        const label=document.createElement("label");label.textContent=title;label.htmlFor="money-"+key;
        const input=document.createElement("input");input.id=label.htmlFor;input.dataset.moneyKey=key;input.type="number";input.min="0";input.max=String(max);input.step="1";input.required=true;
        input.value=key.split(".").reduce((v,k)=>v[k],config);group.append(label,input);limits.append(group);
    }
    for(const [id,name] of Object.entries(moneyRouteNames)){
        const row=document.createElement("tr"),label=document.createElement("td"),field=document.createElement("td");
        label.textContent=`${id} · ${name}`;row.append(label,field);
        if(!config.adventure_coin_routes){
            field.colSpan=4;
            const previous=[];
            if(config.routes?.[id]!==undefined)previous.push(`旧通关直发 ${config.routes[id]} 糖币/人`);
            if(config.ground_routes?.[id]!==undefined)previous.push(`历史掉落 N=${config.ground_routes[id]}`);
            field.textContent=previous.join(" · ")||"—";
        }else{
            const input=document.createElement("input");input.type="number";input.min="0";input.max="8";input.step="1";input.required=true;input.dataset.route=id;input.value=config.adventure_coin_routes[id];input.setAttribute("aria-label",name+"每人份额 N");field.append(input);
            for(const party of [1,4,8]){
                const preview=document.createElement("td");preview.dataset.party=party;row.append(preview);
            }
        }
        routes.append(row);
    }
    document.getElementById("moneyRewardFields").disabled=readOnly;
    document.getElementById("moneyRewardSave").disabled=readOnly;
    document.getElementById("moneyRewardCopy").hidden=!readOnly;
    document.getElementById("moneyRewardPreviewHelp").textContent=readOnly?
        "历史参数快照只读；金额仅按当前每人直发规则测算，不代表当时的发放方式或实际到账。":
        "预览已按每人单局上限裁剪，合计按符合条件人数计算；尚未扣除各人的每日已领金额。";
    updateMoneyEffective();
}
function updateMoneyEffective(){
    const round=document.getElementById("money-adventure_round_limit"),daily=document.getElementById("money-adventure_daily_limit");
    const validLimits=!!round?.validity.valid && !!daily?.validity.valid;
    const roundLimit=Number(round?.value),enabled=roundLimit>0 && Number(daily?.value)>0;
    document.querySelectorAll("#moneyRewardRoutes input").forEach(input=>{
        const route=Number(input.dataset.route);
        const coinValue=route===4||route===13?500:route===12?100:200;
        input.closest("tr").querySelectorAll("[data-party]").forEach(preview=>{
            preview.textContent=input.validity.valid&&validLimits?String(enabled?Math.min(coinValue*Number(input.value),roundLimit)*Number(preview.dataset.party):0):"—";
        });
    });
}
async function loadMoneyRewards(){
    if(moneyRewardSaving)return;
    const request=++moneyRewardLoading;
    try{
        const state=await fetchAPI("/settings/money-rewards");if(request!==moneyRewardLoading)return;
        moneyRewardState=state;
        const select=document.getElementById("moneyRewardVersion");select.replaceChildren(new Option("当前配置（可编辑）","current"));
        for(const entry of [...(state.history||[])].reverse())select.append(new Option(`版本${entry.version} · ${entry.saved_at.startsWith("0001")?"初始配置":new Date(entry.saved_at).toLocaleString("zh-CN")}`,String(entry.version)));
        renderMoneyRewards(state.config);
        document.getElementById("moneyRewardStatus").textContent="已读取当前配置。保存后从下一局生效，历史版本只读保留。";
    }catch(e){document.getElementById("moneyRewardStatus").textContent="加载失败："+e.message;}
}
document.getElementById("moneyRewardForm")?.addEventListener("input",updateMoneyEffective);
document.getElementById("moneyRewardReload")?.addEventListener("click",loadMoneyRewards);
document.getElementById("moneyRewardVersion")?.addEventListener("change",event=>{
    if(!moneyRewardState)return;
    const entry=moneyRewardState.history?.find(v=>String(v.version)===event.target.value);
    renderMoneyRewards(entry?entry.config:moneyRewardState.config,!!entry);
    document.getElementById("moneyRewardStatus").textContent=entry?"正在查看历史版本，未修改当前生效配置。":"正在编辑当前配置。";
});
document.getElementById("moneyRewardCopy")?.addEventListener("click",()=>{
    const version=document.getElementById("moneyRewardVersion").value;
    const entry=moneyRewardState?.history?.find(v=>String(v.version)===version);
    if(!entry)return;
    renderMoneyRewards({...entry.config,adventure_coin_routes:entry.config.adventure_coin_routes||moneyRewardState.config.adventure_coin_routes});
    document.getElementById("moneyRewardStatus").textContent="历史配置已作为草稿，点击保存后生成新版本。";
});
document.getElementById("moneyRewardForm")?.addEventListener("submit",async event=>{
    event.preventDefault();if(!moneyRewardState||moneyRewardSaving)return;
    const config={competitive:{},adventure_coin_routes:{}};
    for(const input of document.querySelectorAll("[data-money-key]")){
        const keys=input.dataset.moneyKey.split(".");if(keys.length===2)config[keys[0]][keys[1]]=Number(input.value);else config[keys[0]]=Number(input.value);
    }
    document.querySelectorAll("#moneyRewardRoutes input").forEach(input=>config.adventure_coin_routes[input.dataset.route]=Number(input.value));
    moneyRewardSaving=true;++moneyRewardLoading;
    document.getElementById("moneyRewardSave").disabled=true;
    try{
        await fetchAPI("/settings/money-rewards",{method:"PUT",body:JSON.stringify({config,version:moneyRewardState.version})});
        moneyRewardSaving=false;await loadMoneyRewards();
        document.getElementById("moneyRewardStatus").textContent="保存成功。已保留历史版本，新开局使用此配置。";
    }catch(e){document.getElementById("moneyRewardStatus").textContent="保存失败："+e.message;}
    finally{moneyRewardSaving=false;document.getElementById("moneyRewardSave").disabled=document.getElementById("moneyRewardFields").disabled;}
});
