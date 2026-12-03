(() => {
  const urlParams = new URLSearchParams(window.location.search);
  const authToken = urlParams.get("token") || "";
  if (urlParams.get("embed") === "1") {
    document.body.classList.add("embed");
  }

  function apiURL(path) {
    const clean = path.startsWith("/") ? `.${path}` : path;
    return clean;
  }

  function authHeaders(extra = {}) {
    return authToken
      ? { Authorization: `Bearer ${authToken}`, ...extra }
      : { ...extra };
  }

  const state = {
    runtimes: [],
    selectedId: null,
    selection: null,
    modelsByRuntime: new Map(),
    loadingModels: new Set(),
    activeTestAbort: null,
  };

  const pickerEl = document.querySelector("agent-model-picker");
  if (pickerEl) {
    pickerEl.addEventListener("change", (e) => {
      state.selection = e.detail || null;
      loadRuntimes(false);
    });
  }

  const listView = document.getElementById("list-view");
  const detailView = document.getElementById("detail-view");
  const runtimeCard = document.getElementById("runtime-card");
  const refreshBtn = document.getElementById("refresh-btn");
  const acpModal = document.getElementById("acp-modal");
  const acpForm = document.getElementById("acp-form");
  const acpFormError = document.getElementById("acp-form-error");
  const toastEl = document.getElementById("toast");

  let toastTimer = null;
  function showToast(msg) {
    toastEl.textContent = msg;
    toastEl.classList.remove("hidden");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => toastEl.classList.add("hidden"), 2600);
  }

  function esc(str) {
    return String(str ?? "")
      .replaceAll("&", "&amp;")
      .replaceAll("<", "&lt;")
      .replaceAll(">", "&gt;")
      .replaceAll('"', "&quot;");
  }

  let gradSeq = 0;
  function brandIcon(id) {
    switch (id) {
      case "claude-code-cli":
        return `<svg viewBox="0 0 32 32" width="28" height="28" aria-hidden="true">
          <rect x="6" y="8" width="20" height="12" rx="1.5" fill="#d97757"/>
          <rect x="4" y="12" width="2" height="5" fill="#d97757"/>
          <rect x="26" y="12" width="2" height="5" fill="#d97757"/>
          <rect x="10" y="12" width="2.5" height="3" fill="#1d1d20"/>
          <rect x="19.5" y="12" width="2.5" height="3" fill="#1d1d20"/>
          <rect x="8" y="20" width="2.5" height="4" fill="#d97757"/>
          <rect x="12" y="20" width="2.5" height="4" fill="#d97757"/>
          <rect x="17.5" y="20" width="2.5" height="4" fill="#d97757"/>
          <rect x="21.5" y="20" width="2.5" height="4" fill="#d97757"/>
        </svg>`;
      case "codex-cli":
        return `<svg viewBox="0 0 32 32" width="28" height="28" aria-hidden="true">
          <rect x="3" y="3" width="26" height="26" rx="7" fill="#ffffff"/>
          <path d="M16 6.5c4.8 0 8.8 3.6 9.3 8.3l-1.8 4.4c-1.1 3.7-4.4 6.3-8.4 6.3-4.9 0-8.8-4-8.8-8.9 0-5.6 4.4-10.1 9.7-10.1Z" fill="#3b5bdb"/>
          <path d="M11.5 13.5 14.5 16l-3 2.5M16 19h4" stroke="#ffffff" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" fill="none"/>
        </svg>`;
      case "opencode-cli":
        return `<svg viewBox="0 0 32 32" width="28" height="28" aria-hidden="true">
          <rect x="8" y="6" width="16" height="20" rx="1.5" fill="none" stroke="#f4f4f5" stroke-width="3.2"/>
          <rect x="12.5" y="12" width="7" height="8" fill="#52525b"/>
        </svg>`;
      case "antigravity-cli": {
        const gid = `agy-grad-${++gradSeq}`;
        return `<svg viewBox="0 0 32 32" width="28" height="28" aria-hidden="true">
          <defs>
            <linearGradient id="${gid}" x1="0%" y1="100%" x2="100%" y2="0%">
              <stop offset="0%" stop-color="#3b82f6"/>
              <stop offset="45%" stop-color="#22c55e"/>
              <stop offset="75%" stop-color="#facc15"/>
              <stop offset="100%" stop-color="#ef4444"/>
            </linearGradient>
          </defs>
          <path d="M7.5 25C10.5 15 13.3 7.5 16 7.5s5.5 7.5 8.5 17.5c-2.6-3.8-5.4-5.7-8.5-5.7S10.1 21.2 7.5 25Z" fill="url(#${gid})"/>
        </svg>`;
      }
      default:
        return `<svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="#a1a1aa" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <circle cx="12" cy="12" r="9"/>
          <path d="M10 9v3a2 2 0 0 0 4 0V9M10 9V7M14 9V7M12 14v3"/>
        </svg>`;
    }
  }

  function hasDiagnostic(rt, code) {
    return (rt.diagnostics || []).some((d) => d.code === code);
  }

  function statusSubtitle(rt) {
    if (!rt.installed) {
      return { text: "Not installed", warn: true };
    }
    if (hasDiagnostic(rt, "runtime-incompatible")) {
      return {
        text: `${rt.version ? `v${rt.version} · ` : ""}CLI incompatible`,
        warn: true,
      };
    }
    if (hasDiagnostic(rt, "signed-out")) {
      return {
        text: `${rt.version ? `v${rt.version} · ` : ""}Signed out`,
        warn: true,
      };
    }
    return {
      text: rt.version ? `Installed · v${rt.version}` : "Installed",
      warn: false,
    };
  }

  function statusBadges(rt) {
    const badges = [];
    if (rt.isDefault) {
      badges.push(`<span class="pill">Default</span>`);
    }
    if (rt.updateAvailable) {
      badges.push(`<span class="pill">Update available</span>`);
    }
    if (hasDiagnostic(rt, "signed-out")) {
      badges.push(`<span class="pill pill-warn">Signed out</span>`);
    }
    if (rt.isPlugin) {
      badges.push(`<span class="pill">ACP</span>`);
    }
    return badges.join("");
  }

  function renderLimits(limits) {
    if (!limits || !limits.length) return "";
    return `<div class="limits-stack">
      ${limits
        .slice(0, 2)
        .map((l) => {
          const pct = Math.max(0, Math.min(100, Math.round(l.usedPercent || 0)));
          const label = l.label || l.id || "Limit";
          return `<div class="limit-item">
            <span>${esc(label)}</span>
            <div class="limit-bar"><div class="limit-fill ${pct >= 75 ? "high" : ""}" style="width:${pct}%"></div></div>
            <span class="limit-pct">${pct}%</span>
          </div>`;
        })
        .join("")}
    </div>`;
  }

  function renderList() {
    const rows = state.runtimes.map((rt) => {
      const sub = statusSubtitle(rt);
      const incompatible = hasDiagnostic(rt, "runtime-incompatible");
      const canToggle = rt.installed && !incompatible;
      return `<div class="runtime-row" role="listitem" data-runtime-id="${esc(rt.id)}">
        <div class="row-left">
          <div class="brand-icon">${brandIcon(rt.id)}</div>
          <div class="row-info">
            <div class="row-title-line">
              <span class="row-title">${esc(rt.name)}</span>
              ${statusBadges(rt)}
            </div>
            <div class="row-subtitle ${sub.warn ? "warn" : ""}">${esc(sub.text)}</div>
          </div>
        </div>
        <div class="row-right">
          ${renderLimits(rt.limits)}
          <label class="switch" title="${canToggle ? "Enable or disable runtime" : "Runtime unavailable"}" data-no-nav="1">
            <input type="checkbox" data-toggle-id="${esc(rt.id)}" ${rt.enabled ? "checked" : ""} ${canToggle ? "" : "disabled"} />
            <span class="slider"></span>
          </label>
          <span class="chevron" aria-hidden="true">
            <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </span>
        </div>
      </div>`;
    });

    rows.push(`<div class="runtime-row footer-row" role="listitem">
      <div class="row-left">
        <div class="brand-icon">${brandIcon("acp-plugin")}</div>
        <div class="row-info">
          <div class="row-title-line">
            <span class="row-title">More coding agents</span>
          </div>
          <div class="row-subtitle">Plugins can add other ACP agents.</div>
        </div>
      </div>
      <div class="row-right">
        <button id="open-acp-btn" class="btn btn-secondary" type="button">Add ACP agent</button>
      </div>
    </div>`);

    runtimeCard.innerHTML = rows.join("");

    runtimeCard.querySelectorAll(".runtime-row[data-runtime-id]").forEach((row) => {
      row.addEventListener("click", (e) => {
        if (e.target.closest("[data-no-nav]")) return;
        openDetail(row.dataset.runtimeId);
      });
    });

    runtimeCard.querySelectorAll("input[data-toggle-id]").forEach((input) => {
      input.addEventListener("change", async (e) => {
        const id = e.target.dataset.toggleId;
        const enabled = e.target.checked;
        e.target.disabled = true;
        try {
          await updateRuntime(id, { enabled });
          showToast(`${enabled ? "Enabled" : "Disabled"} ${findRuntime(id)?.name || id}`);
        } catch (err) {
          e.target.checked = !enabled;
          showToast(err.message);
        } finally {
          renderList();
        }
      });
    });

    document.getElementById("open-acp-btn")?.addEventListener("click", openAcpModal);
  }

  function findRuntime(id) {
    return state.runtimes.find((r) => r.id === id);
  }

  function openDetail(id) {
    state.selectedId = id;
    listView.classList.add("hidden");
    detailView.classList.remove("hidden");
    renderDetail();
  }

  function closeDetail() {
    stopActiveTest();
    state.selectedId = null;
    detailView.classList.add("hidden");
    listView.classList.remove("hidden");
    renderList();
  }

  function renderAuthValue(auth) {
    const status = auth?.status || "unknown";
    let badge = `<span class="row-subtitle">Not verified (load models to check)</span>`;
    if (status === "signed-in") {
      badge = `<span class="pill pill-success">Signed in</span>`;
    } else if (status === "signed-out") {
      badge = `<span class="pill pill-warn">Signed out</span>`;
    }
    const account = auth?.account ? ` <span>· ${esc(auth.account)}</span>` : "";
    const billing =
      auth?.billing && auth.billing !== "unknown"
        ? ` <span class="pill">${esc(auth.billing)}</span>`
        : "";
    return `${badge}${account}${billing}`;
  }

  function renderDetail() {
    const rt = findRuntime(state.selectedId);
    if (!rt) {
      closeDetail();
      return;
    }
    const models = state.modelsByRuntime.get(rt.id) || [];
    const isLoadingModels = state.loadingModels.has(rt.id);
    const incompatible = hasDiagnostic(rt, "runtime-incompatible");
    const canToggle = rt.installed && !incompatible;

    const canInstall = !rt.installed && Boolean(rt.installCommand);
    const canUpdate = rt.installed && Boolean(rt.updateCommand);
    const needsUpdate = rt.updateAvailable || incompatible;
    const actionLabel = canInstall ? "Install" : "Update";
    const actionCmd = canInstall ? rt.installCommand : rt.updateCommand;

    const diagsHtml = (rt.diagnostics || [])
      .map(
        (d) => `<div class="diag-box">
          <div><strong>${esc(d.code)}</strong>: ${esc(d.message)}</div>
          ${d.command ? `<code class="diag-cmd mono">${esc(d.command)}</code>` : ""}
        </div>`
      )
      .join("");

    const installActionHtml =
      canInstall || canUpdate
        ? `<button id="install-runtime-btn" class="btn ${canInstall || needsUpdate ? "btn-primary" : "btn-secondary"} btn-sm" type="button" title="${esc(actionCmd)}">${actionLabel}</button>`
        : rt.installUrl
          ? `<a class="btn btn-secondary btn-sm" href="${esc(rt.installUrl)}" target="_blank" rel="noreferrer">Install guide</a>`
          : "";

    const modelsHtml = isLoadingModels
      ? `<div class="row-subtitle">Probing models from ${esc(rt.name)}…</div>`
      : models.length
        ? `<div class="model-list">
            ${models
              .map((m) => {
                const isSelected = rt.defaultModel === m.id;
                const levels = m.nativeReasoningLevels || [];
                return `<div class="model-item ${isSelected ? "selected" : ""}" data-select-model="${esc(m.id)}" data-default-level="${esc(levels[0] || "")}">
                  <div>
                    <div class="model-name">${isSelected ? `<span style="color:var(--accent)">✓</span>` : ""}${esc(m.name)}</div>
                    <div class="model-id mono">${esc(m.id)}</div>
                  </div>
                  <div class="chip-row">
                    ${levels
                      .map((lvl) => {
                        const activeLvl = isSelected && rt.defaultReasoningLevel === lvl;
                        return `<button type="button" class="pill pill-btn ${activeLvl ? "active" : ""}" data-select-model="${esc(m.id)}" data-select-level="${esc(lvl)}">${esc(lvl)}</button>`;
                      })
                      .join("")}
                    ${m.contextWindow ? `<span class="pill">${Math.round(m.contextWindow / 1000)}k ctx</span>` : ""}
                  </div>
                </div>`;
              })
              .join("")}
          </div>`
        : `<div class="row-subtitle">No models loaded yet. Click <strong>Load models</strong> to probe this CLI.</div>`;

    const activeModelForRuntime = rt.defaultModel || "";
    const activeLevelForRuntime = rt.defaultReasoningLevel || "";
    const selectedModelObj =
      models.find((m) => m.id === activeModelForRuntime) || models[0] || null;
    const modelOptions = models.length
      ? models
          .map(
            (m) =>
              `<option value="${esc(m.id)}" ${selectedModelObj && m.id === selectedModelObj.id ? "selected" : ""}>${esc(m.name)} (${esc(m.id)})</option>`
          )
          .join("")
      : `<option value="">Auto-detect default model</option>`;
    const reasoningOptions =
      selectedModelObj && (selectedModelObj.nativeReasoningLevels || []).length
        ? selectedModelObj.nativeReasoningLevels
            .map(
              (lvl) =>
                `<option value="${esc(lvl)}" ${lvl === activeLevelForRuntime ? "selected" : ""}>${esc(lvl)}</option>`
            )
            .join("")
        : `<option value="">Default</option>`;

    detailView.innerHTML = `
      <button id="back-btn" class="back-btn" type="button">
        <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polyline points="15 18 9 12 15 6" />
        </svg>
        Coding agents on this computer
      </button>

      <div class="detail-header">
        <div class="detail-title-group">
          <div class="brand-icon">${brandIcon(rt.id)}</div>
          <div>
            <div class="row-title-line">
              <h1 class="detail-title">${esc(rt.name)}</h1>
              ${statusBadges(rt)}
            </div>
            <div class="row-subtitle mono">${esc(rt.id)}</div>
          </div>
        </div>
        <div class="detail-actions">
          ${
            !rt.isDefault
              ? `<button id="set-default-btn" class="btn btn-secondary btn-sm" type="button">Set as default</button>`
              : ""
          }
          <label class="switch">
            <input id="detail-toggle" type="checkbox" ${rt.enabled ? "checked" : ""} ${canToggle ? "" : "disabled"} />
            <span class="slider"></span>
          </label>
        </div>
      </div>

      <div class="section-card">
        <div class="section-header">
          <h2 class="section-title">Environment &amp; Status</h2>
          <div style="display:flex; gap:8px; align-items:center;">
            ${installActionHtml}
            <button id="detail-recheck-btn" class="btn btn-secondary btn-sm" type="button">Recheck</button>
          </div>
        </div>
        <div class="kv-grid">
          <div class="kv-label">Status</div>
          <div class="kv-value">${rt.installed ? `<span class="pill pill-success">Installed</span>` : `<span class="pill pill-danger">Not installed</span>`}</div>
          <div class="kv-label">Version</div>
          <div class="kv-value mono">${esc(rt.version || "—")}${rt.testedVersion ? ` <span class="row-subtitle">(tested: v${esc(rt.testedVersion)})</span>` : ""}</div>
          <div class="kv-label">Binary path</div>
          <div class="kv-value mono">${esc(rt.binaryPath || "Not found")}${rt.binarySource ? ` <span class="pill">${esc(rt.binarySource)}</span>` : ""}</div>
          <div class="kv-label">Account / Auth</div>
          <div class="kv-value">${renderAuthValue(rt.auth)}</div>
          ${rt.loginCommand ? `<div class="kv-label">Login command</div><div class="kv-value mono">${esc(rt.loginCommand)}</div>` : ""}
          ${actionCmd ? `<div class="kv-label">${actionLabel} command</div><div class="kv-value mono">${esc(actionCmd)}</div>` : ""}
          ${(rt.limits || []).length ? `<div class="kv-label">Usage limits</div><div class="kv-value">${renderLimits(rt.limits)}</div>` : ""}
        </div>
        ${diagsHtml}
        <div id="install-console" class="console-output hidden"></div>
        <div id="install-meta" class="console-meta hidden"></div>
      </div>

      <div class="section-card">
        <div class="section-header">
          <h2 class="section-title">Configuration</h2>
          ${rt.isPlugin ? `<button id="remove-acp-btn" class="btn btn-danger btn-sm" type="button">Remove agent</button>` : ""}
        </div>
        <label class="field">
          <span>Permission mode</span>
          <select id="perm-mode-select">
            ${(rt.permissionModes || [])
              .map((mode) => `<option value="${esc(mode)}" ${mode === rt.permissionMode ? "selected" : ""}>${esc(mode)}</option>`)
              .join("")}
          </select>
        </label>
        <div class="field">
          <span>Custom binary path override (absolute path)</span>
          <div class="inline-input">
            <input id="binary-path-input" class="mono" value="${esc(rt.configuredBinaryPath || "")}" placeholder="/usr/local/bin/..." />
            <button id="save-binary-btn" class="btn btn-secondary btn-sm" type="button">Save</button>
            ${rt.configuredBinaryPath ? `<button id="clear-binary-btn" class="btn btn-secondary btn-sm" type="button">Clear</button>` : ""}
          </div>
        </div>
      </div>

      <div class="section-card">
        <div class="section-header">
          <h2 class="section-title">Available Models (${models.length})</h2>
          <button id="load-models-btn" class="btn btn-secondary btn-sm" type="button" ${!rt.installed || isLoadingModels ? "disabled" : ""}>
            ${models.length ? "Refresh models" : "Load models"}
          </button>
        </div>
        ${modelsHtml}
      </div>

      <div class="section-card">
        <div class="section-header">
          <h2 class="section-title">Quick Test (Read-Only + MCP Tool Bridge)</h2>
        </div>
        <div class="field-row">
          <label class="field">
            <span>Model</span>
            <select id="test-model-select">${modelOptions}</select>
          </label>
          <label class="field">
            <span>Reasoning</span>
            <select id="test-reasoning-select">${reasoningOptions}</select>
          </label>
        </div>
        <label class="field">
          <span>Prompt</span>
          <input id="test-prompt-input" value="Call get_host_status and summarize in one short sentence." />
        </label>
        <div style="display:flex; gap:8px; margin-top:4px;">
          <button id="run-test-btn" class="btn btn-primary btn-sm" type="button" ${!canToggle ? "disabled" : ""}>Run test</button>
          <button id="stop-test-btn" class="btn btn-secondary btn-sm hidden" type="button">Stop</button>
        </div>
        <div id="test-console" class="console-output hidden"></div>
        <div id="test-meta" class="console-meta hidden"></div>
      </div>
    `;

    document.getElementById("back-btn").addEventListener("click", closeDetail);

    document.getElementById("detail-toggle")?.addEventListener("change", async (e) => {
      try {
        await updateRuntime(rt.id, { enabled: e.target.checked });
        showToast(`${e.target.checked ? "Enabled" : "Disabled"} ${rt.name}`);
      } catch (err) {
        showToast(err.message);
      }
      renderDetail();
    });

    document.getElementById("set-default-btn")?.addEventListener("click", async () => {
      try {
        await apiJSON(`/api/runtimes/${encodeURIComponent(rt.id)}/default`, { method: "POST" });
        await loadRuntimes(false);
        showToast(`${rt.name} set as default`);
        renderDetail();
      } catch (err) {
        showToast(err.message);
      }
    });

    document.getElementById("detail-recheck-btn")?.addEventListener("click", async () => {
      await loadRuntimes(true);
      renderDetail();
      showToast("Rechecked runtimes");
    });

    document.getElementById("perm-mode-select")?.addEventListener("change", async (e) => {
      try {
        await updateRuntime(rt.id, { permissionMode: e.target.value });
        showToast(`Permission mode updated to ${e.target.value}`);
      } catch (err) {
        showToast(err.message);
      }
      renderDetail();
    });

    document.getElementById("save-binary-btn")?.addEventListener("click", async () => {
      const val = document.getElementById("binary-path-input").value.trim();
      try {
        await updateRuntime(rt.id, { binaryPath: val });
        showToast("Binary path updated");
      } catch (err) {
        showToast(err.message);
      }
      renderDetail();
    });

    document.getElementById("clear-binary-btn")?.addEventListener("click", async () => {
      try {
        await updateRuntime(rt.id, { binaryPath: "" });
        showToast("Cleared custom binary path");
      } catch (err) {
        showToast(err.message);
      }
      renderDetail();
    });

    document.getElementById("remove-acp-btn")?.addEventListener("click", async () => {
      try {
        await apiJSON(`/api/runtimes/acp/${encodeURIComponent(rt.id)}`, { method: "DELETE" });
        await loadRuntimes(false);
        showToast(`Removed ${rt.name}`);
        closeDetail();
      } catch (err) {
        showToast(err.message);
      }
    });

    document.getElementById("install-runtime-btn")?.addEventListener("click", () => {
      runInstallOrUpdate(rt.id, canInstall ? "install" : "update");
    });
    document.getElementById("load-models-btn")?.addEventListener("click", () => loadModels(rt.id, models.length > 0));
    document.getElementById("run-test-btn")?.addEventListener("click", () => runLiveTest(rt.id));
    document.getElementById("stop-test-btn")?.addEventListener("click", stopActiveTest);

    detailView.querySelectorAll(".model-item[data-select-model]").forEach((row) => {
      row.addEventListener("click", (e) => {
        if (e.target.closest("button[data-select-level]")) return;
        selectModel(rt.id, row.dataset.selectModel, row.dataset.defaultLevel || "");
      });
    });

    detailView.querySelectorAll("button[data-select-level]").forEach((btn) => {
      btn.addEventListener("click", (e) => {
        e.stopPropagation();
        selectModel(rt.id, btn.dataset.selectModel, btn.dataset.selectLevel || "");
      });
    });

    document.getElementById("test-model-select")?.addEventListener("change", (e) => {
      const m = models.find((item) => item.id === e.target.value);
      const rSel = document.getElementById("test-reasoning-select");
      if (!rSel) return;
      const lvls = m?.nativeReasoningLevels || [];
      rSel.innerHTML = lvls.length
        ? lvls.map((l) => `<option value="${esc(l)}">${esc(l)}</option>`).join("")
        : `<option value="">Default</option>`;
    });
  }

  async function selectModel(runtime, model, reasoningLevel) {
    try {
      const data = await apiJSON("/api/selection", {
        method: "PUT",
        body: JSON.stringify({ runtime, model, reasoningLevel }),
      });
      state.selection = data.selection;
      const rt = findRuntime(runtime);
      if (rt) {
        rt.defaultModel = model;
        rt.defaultReasoningLevel = reasoningLevel;
      }
      showToast(`Default model for ${rt?.name || runtime}: ${model}${reasoningLevel ? ` (${reasoningLevel})` : ""}`);
      renderDetail();
    } catch (err) {
      showToast(err.message);
    }
  }

  async function runInstallOrUpdate(id, action) {
    const btn = document.getElementById("install-runtime-btn");
    const consoleEl = document.getElementById("install-console");
    const metaEl = document.getElementById("install-meta");
    if (!btn || !consoleEl || !metaEl) return;

    btn.disabled = true;
    btn.textContent = action === "install" ? "Installing…" : "Updating…";
    consoleEl.classList.remove("hidden");
    metaEl.classList.remove("hidden");
    consoleEl.textContent = "";
    metaEl.textContent = "Running…";

    try {
      const res = await fetch(apiURL(`/api/runtimes/${encodeURIComponent(id)}/install`), {
        method: "POST",
        headers: authHeaders({ "Content-Type": "application/json" }),
        body: JSON.stringify({ action }),
      });
      if (!res.ok || !res.body) {
        const errData = await res.json().catch(() => ({}));
        throw new Error(errData.error || `HTTP ${res.status}`);
      }
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buf = "";

      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buf += decoder.decode(value, { stream: true });
        const parts = buf.split("\n\n");
        buf = parts.pop() || "";

        for (const frame of parts) {
          let eventType = "message";
          let dataStr = "";
          for (const line of frame.split("\n")) {
            if (line.startsWith("event:")) eventType = line.slice(6).trim();
            else if (line.startsWith("data:")) dataStr += line.slice(5).trim();
          }
          if (!dataStr) continue;
          const payload = JSON.parse(dataStr);
          if (eventType === "log") {
            consoleEl.textContent += (payload.line || "") + "\n";
          } else if (eventType === "error") {
            consoleEl.textContent += `[error] ${payload.message || "Unknown error"}\n`;
            metaEl.textContent = "Failed";
          } else if (eventType === "done") {
            if (payload.runtime) {
              const idx = state.runtimes.findIndex((r) => r.id === id);
              if (idx >= 0) state.runtimes[idx] = payload.runtime;
            }
            if (payload.ok) {
              metaEl.textContent = "Completed — rechecked runtime status.";
              showToast(`${action === "install" ? "Installed" : "Updated"} ${findRuntime(id)?.name || id}`);
              setTimeout(() => {
                if (state.selectedId === id) renderDetail();
              }, 900);
            } else {
              consoleEl.textContent += `\n[error] ${payload.error || "Command exited with error"}\n`;
              metaEl.textContent = "Failed";
              btn.disabled = false;
              btn.textContent = action === "install" ? "Install" : "Update";
            }
          }
          consoleEl.scrollTop = consoleEl.scrollHeight;
        }
      }
    } catch (err) {
      consoleEl.textContent += `[error] ${err.message}\n`;
      metaEl.textContent = "Failed";
      btn.disabled = false;
      btn.textContent = action === "install" ? "Install" : "Update";
    }
  }

  async function apiJSON(url, opts = {}) {
    const res = await fetch(apiURL(url), {
      headers: authHeaders({ "Content-Type": "application/json", ...(opts.headers || {}) }),
      ...opts,
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      throw new Error(data.error || `Request failed (${res.status})`);
    }
    return data;
  }

  async function loadRuntimes(recheck = false) {
    refreshBtn.classList.add("spinning");
    try {
      const data = await apiJSON(`/api/runtimes?recheck=${recheck ? "true" : "false"}`);
      state.runtimes = data.runtimes || [];
      state.selection = data.selection || null;
      pickerEl?.refreshSelection?.();
      if (state.selectedId) {
        renderDetail();
      } else {
        renderList();
      }
    } catch (err) {
      runtimeCard.innerHTML = `<div class="loading-row">Failed to load runtimes: ${esc(err.message)}</div>`;
    } finally {
      refreshBtn.classList.remove("spinning");
    }
  }

  async function updateRuntime(id, patch) {
    const updated = await apiJSON(`/api/runtimes/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify(patch),
    });
    const idx = state.runtimes.findIndex((r) => r.id === id);
    if (idx >= 0) state.runtimes[idx] = updated;
    return updated;
  }

  async function loadModels(id, recheck = false) {
    state.loadingModels.add(id);
    renderDetail();
    try {
      const data = await apiJSON(`/api/runtimes/${encodeURIComponent(id)}/models?recheck=${recheck ? "true" : "false"}`);
      state.modelsByRuntime.set(id, data.models || []);
      if (data.runtime) {
        const idx = state.runtimes.findIndex((r) => r.id === id);
        if (idx >= 0) state.runtimes[idx] = data.runtime;
      }
    } catch (err) {
      showToast(err.message);
    } finally {
      state.loadingModels.delete(id);
      if (state.selectedId === id) renderDetail();
    }
  }

  function stopActiveTest() {
    if (state.activeTestAbort) {
      state.activeTestAbort.abort();
      state.activeTestAbort = null;
    }
  }

  async function runLiveTest(id) {
    stopActiveTest();
    const model = document.getElementById("test-model-select")?.value || "";
    const reasoningLevel = document.getElementById("test-reasoning-select")?.value || "";
    const prompt = document.getElementById("test-prompt-input")?.value || "";
    const consoleEl = document.getElementById("test-console");
    const metaEl = document.getElementById("test-meta");
    const runBtn = document.getElementById("run-test-btn");
    const stopBtn = document.getElementById("stop-test-btn");

    consoleEl.classList.remove("hidden");
    metaEl.classList.remove("hidden");
    consoleEl.textContent = "Starting session…\n";
    metaEl.textContent = "Streaming…";
    runBtn.disabled = true;
    stopBtn.classList.remove("hidden");

    const controller = new AbortController();
    state.activeTestAbort = controller;

    try {
      const res = await fetch(apiURL(`/api/runtimes/${encodeURIComponent(id)}/test`), {
        method: "POST",
        headers: authHeaders({ "Content-Type": "application/json" }),
        body: JSON.stringify({ model, reasoningLevel, prompt }),
        signal: controller.signal,
      });
      if (!res.ok || !res.body) {
        const errData = await res.json().catch(() => ({}));
        throw new Error(errData.error || `HTTP ${res.status}`);
      }

      consoleEl.textContent = "";
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buf = "";

      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buf += decoder.decode(value, { stream: true });
        const parts = buf.split("\n\n");
        buf = parts.pop() || "";

        for (const frame of parts) {
          let eventType = "message";
          let dataStr = "";
          for (const line of frame.split("\n")) {
            if (line.startsWith("event:")) eventType = line.slice(6).trim();
            else if (line.startsWith("data:")) dataStr += line.slice(5).trim();
          }
          if (!dataStr) continue;
          const payload = JSON.parse(dataStr);
          if (eventType === "session") {
            if (payload.type === "text_delta") {
              consoleEl.textContent += payload.delta || "";
            } else if (payload.type === "tool_started") {
              consoleEl.textContent += `[tool] ${payload.callId}\n`;
            } else if (payload.type === "usage" && payload.usage) {
              const u = payload.usage;
              metaEl.textContent = `Tokens — in: ${u.input || 0}, out: ${u.output || 0}, cacheRead: ${u.cacheRead || 0}`;
            }
          } else if (eventType === "done") {
            metaEl.textContent = `Done (${payload.status || "completed"})${payload.error ? ` — ${payload.error}` : ""}`;
          } else if (eventType === "error") {
            consoleEl.textContent += `\n[error] ${payload.message || "Unknown error"}`;
            metaEl.textContent = "Failed";
          }
          consoleEl.scrollTop = consoleEl.scrollHeight;
        }
      }
    } catch (err) {
      if (err.name === "AbortError") {
        metaEl.textContent = "Stopped";
      } else {
        consoleEl.textContent += `\n[error] ${err.message}`;
        metaEl.textContent = "Failed";
      }
    } finally {
      state.activeTestAbort = null;
      if (runBtn) runBtn.disabled = false;
      if (stopBtn) stopBtn.classList.add("hidden");
    }
  }

  function openAcpModal() {
    acpForm.reset();
    acpFormError.classList.add("hidden");
    acpModal.classList.remove("hidden");
  }

  function closeAcpModal() {
    acpModal.classList.add("hidden");
  }

  document.getElementById("acp-modal-close").addEventListener("click", closeAcpModal);
  document.getElementById("acp-cancel-btn").addEventListener("click", closeAcpModal);
  acpModal.addEventListener("click", (e) => {
    if (e.target === acpModal) closeAcpModal();
  });

  acpForm.addEventListener("submit", async (e) => {
    e.preventDefault();
    acpFormError.classList.add("hidden");
    const fd = new FormData(acpForm);
    const argsStr = String(fd.get("args") || "acp").trim();
    const body = {
      id: String(fd.get("id") || "").trim(),
      name: String(fd.get("name") || "").trim(),
      binary: String(fd.get("binary") || "").trim(),
      args: argsStr ? argsStr.split(/\s+/) : ["acp"],
      loginCommand: String(fd.get("loginCommand") || "").trim(),
      httpMcp: fd.get("httpMcp") === "on",
    };
    try {
      await apiJSON("/api/runtimes/acp", { method: "POST", body: JSON.stringify(body) });
      closeAcpModal();
      await loadRuntimes(false);
      showToast(`Added ${body.name}`);
    } catch (err) {
      acpFormError.textContent = err.message;
      acpFormError.classList.remove("hidden");
    }
  });

  refreshBtn.addEventListener("click", () => loadRuntimes(true));

  loadRuntimes(false);
})();
