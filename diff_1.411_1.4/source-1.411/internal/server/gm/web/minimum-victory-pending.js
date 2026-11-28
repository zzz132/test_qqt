"use strict";

// A bounded, read-only page of observations. No persisted/read cursor and no
// action endpoint: an observation does not identify a final winner or a debit.
(() => {
    const section = document.getElementById("securityTab");
    const panel = document.getElementById("minimumVictoryPending");
    if (!section || !panel) return;
    const body = document.getElementById("minimumVictoryPendingRows");
    const status = document.getElementById("minimumVictoryPendingStatus");
    const count = document.getElementById("minimumVictoryPendingCount");
    const pageLabel = document.getElementById("minimumVictoryPendingPage");
    const refresh = document.getElementById("minimumVictoryPendingRefresh");
    const next = document.getElementById("minimumVictoryPendingNext");
    const limit = 50;
    const state = {key: "", rows: [], page: 1, next: 0, more: false, loaded: false};
    let serial = 0, pending = null, active = false, paused = false;

    const integer = (n, min = 0, max = Number.MAX_SAFE_INTEGER) => Number.isSafeInteger(n) && n >= min && n <= max;
    const uint32 = n => integer(n, 1, 0xffffffff);
    const text = (tag, value) => {
        const node = document.createElement(tag);
        node.textContent = String(value);
        return node;
    };
    const seconds = (value, scale, digits) => {
        const remainder = value % scale;
        return String(Math.floor(value / scale)) + (remainder ? "." + String(remainder).padStart(digits, "0").replace(/0+$/, "") : "") + " 秒";
    };
    const amount = value => value === null ? "待结算" : value.toLocaleString("zh-CN");
    const recordedAt = value => {
        if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$/.test(value)) return value;
        const date = new Date(value);
        return Number.isNaN(date.getTime()) ? value : date.toLocaleString("zh-CN", {hour12: false});
    };
    function controls(busy) {
        panel.setAttribute("aria-busy", String(busy));
        refresh.disabled = busy;
        next.disabled = busy || !state.more;
    }
    function render(rows, page, loaded) {
        const fragment = document.createDocumentFragment();
        for (const row of rows) {
            const tr = document.createElement("tr");
            const proof = row.proof;
            const values = [row.owner_uin, `${row.game_id} / ${row.stage_id}`, proof.map_id,
                `${seconds(proof.elapsed_ns, 1000000000, 9)} / ${seconds(proof.minimum_ms, 1000, 3)}`,
                `${amount(row.normal_final_award)} / ${amount(row.requested_deduction)}`, recordedAt(row.created_utc)];
            ["账号", "对局 / 关卡", "地图", "已观察用时 / 门槛", "最终经验 / 扣额", "记录时间"].forEach((label, index) => {
                const td = text("td", values[index]);
                td.dataset.label = label;
                tr.appendChild(td);
            });
            fragment.appendChild(tr);
        }
        if (!rows.length) {
            const tr = document.createElement("tr");
            const td = text("td", loaded ? (page === 1 ? "暂无待核对局。" : "本页暂无待核记录，可刷新从第一页重新查看。") : "打开此页读取待核记录。");
            td.colSpan = 6;
            td.dataset.pendingMessage = "true";
            tr.appendChild(td);
            fragment.appendChild(tr);
        }
        body.replaceChildren(fragment);
        count.textContent = loaded ? `本页 ${rows.length} 条` : "未读取";
        pageLabel.textContent = `第 ${page} 页 · 每页最多 ${limit} 条`;
    }
    function clearIdentity(key = "") {
        state.key = key;
        state.rows = [];
        state.page = 1;
        state.next = 0;
        state.more = false;
        state.loaded = false;
        render([], 1, false);
    }
    function stopRequest() {
        serial++;
        if (pending) {
            clearTimeout(pending.timer);
            pending.controller.abort();
            pending = null;
        }
        controls(false);
    }
    function validate(report, after) {
        if (report.action !== "pending_review_no_charge" || report.after !== after ||
            !integer(report.next_cursor, after) || typeof report.has_more !== "boolean" ||
            !Array.isArray(report.proofs) || report.proofs.length > limit) throw new Error("format");
        let previous = after;
        for (const row of report.proofs) {
            const proof = row?.proof;
            if (!integer(row?.cursor, previous + 1, report.next_cursor) || !uint32(row.owner_uin) ||
                !uint32(row.game_id) || !uint32(row.stage_id) || row.state !== "pending_final_award" ||
                !proof || proof.game_id !== row.game_id || proof.stage_id !== row.stage_id ||
                !uint32(proof.map_id) || !integer(proof.elapsed_ns) || !uint32(proof.minimum_ms) ||
                typeof row.created_utc !== "string" || row.created_utc.length > 160 ||
                !(row.normal_final_award === null || integer(row.normal_final_award, 0, 0xffffffff)) ||
                !(row.requested_deduction === null || integer(row.requested_deduction))) throw new Error("format");
            previous = row.cursor;
        }
        if (report.next_cursor !== previous || (report.has_more && !report.proofs.length)) throw new Error("format");
    }
    async function load(after = 0, page = 1) {
        if (pending || !active || !integer(after) || !integer(page, 1)) return;
        const request = ++serial;
        const focused = document.activeElement;
        const controller = new AbortController();
        let timedOut = false;
        const timer = setTimeout(() => { timedOut = true; controller.abort(); }, 10000);
        pending = {controller, timer};
        controls(true);
        status.dataset.error = "false";
        status.textContent = "正在读取待核对局…";
        try {
            // A different principal/database may answer a previous page cursor.
            // Clear that identity immediately and request its own first page.
            for (let attempt = 0; attempt < 2; attempt++) {
                const response = await fetch(`/gm/api/minimum-victory-pending?after=${after}&limit=${limit}`,
                    {method: "GET", credentials: "same-origin", cache: "no-store", signal: controller.signal});
                if (request !== serial) return;
                if (response.status === 401 || response.status === 403) {
                    clearIdentity();
                    status.dataset.error = "true";
                    status.textContent = "管理员认证已失效或无权查看，原记录已清除；请重新认证后刷新。";
                    return;
                }
                if (!response.ok) throw new Error(response.status === 503 ? "unavailable" : "read");
                const report = await response.json();
                if (request !== serial) return;
                if (!report || typeof report.principal !== "string" || !report.principal ||
                    typeof report.stream_id !== "string" || !/^[a-f0-9]{64}$/.test(report.stream_id)) throw new Error("format");
                const key = JSON.stringify([report.principal, report.stream_id]);
                if (state.key !== key) {
                    clearIdentity(key);
                    if (after !== 0) { after = 0; page = 1; continue; }
                }
                validate(report, after);
                // Build detached cells first; commit the displayed page before
                // advancing its in-memory navigation cursor.
                render(report.proofs, page, true);
                state.rows = report.proofs;
                state.page = page;
                state.next = report.next_cursor;
                state.more = report.has_more;
                state.loaded = true;
                status.textContent = report.proofs.length ? `已读取本页 ${report.proofs.length} 条待核记录；最终经验尚未结算。` : "本页暂无待核记录。可刷新重新查看。";
                return;
            }
            throw new Error("format");
        } catch (error) {
            if (request !== serial) return;
            const reason = timedOut ? "读取超时，请刷新重试。" : error.message === "unavailable" ?
                "待核记录暂不可用；请稍后刷新，或检查管理员认证是否已配置。" : error.message === "format" ?
                "待核记录格式异常，请刷新重试。" : "读取失败，请刷新重试。";
            status.dataset.error = "true";
            status.textContent = reason + (state.loaded ? " 已显示的记录保留，可能已变化。" : "");
        } finally {
            clearTimeout(timer);
            if (request === serial) {
                pending = null;
                controls(false);
                if ((focused === refresh || focused === next) && document.activeElement === document.body && active) {
                    (focused.disabled ? refresh : focused).focus({preventScroll: true});
                }
            }
        }
    }
    function reconcile() {
        const visible = !paused && !document.hidden && section.classList.contains("active") && !section.hidden;
        if (active === visible) return;
        active = visible;
        if (!visible) stopRequest();
        else load();
    }
    refresh.addEventListener("click", () => load());
    next.addEventListener("click", () => { if (state.more) load(state.next, state.page + 1); });
    const observer = new MutationObserver(reconcile);
    const observe = () => observer.observe(section, {attributes: true, attributeFilter: ["class", "hidden"]});
    observe();
    document.addEventListener("DOMContentLoaded", reconcile);
    document.addEventListener("visibilitychange", reconcile);
    window.addEventListener("pagehide", () => { paused = true; observer.disconnect(); reconcile(); });
    window.addEventListener("pageshow", () => { paused = false; observe(); reconcile(); });
    render([], 1, false);
    controls(false);
    reconcile();
})();
