(() => {
  const urlParams = new URLSearchParams(window.location.search);
  const authToken = urlParams.get("token") || "";
  const scopedAppId = urlParams.get("app") || "";
  if (urlParams.get("embed") === "1") {
    document.body.classList.add("embed");
  }

  function apiURL(path) {
    const clean = path.startsWith("/") ? `.${path}` : path;
    return clean;
  }

  function authHeaders(extra = {}) {
    const headers = { ...extra };
    if (authToken) headers.Authorization = `Bearer ${authToken}`;
    if (scopedAppId) headers["X-Agent-App-ID"] = scopedAppId;
    return headers;
  }

  const I18N = {
    en: {
      pageTitle: "Local Agent Runtimes",
      pageSubtitle: "Manage installed CLI runtimes, accounts, and usage limits.",
      scanningRuntimes: "Scanning installed agent runtimes…",
      checkingAgents: "Checking runtimes… ({done}/{total})",
      customAcpTitle: "Custom ACP",
      customAcpSub: "Register any ACP-compatible CLI runtime.",
      addRuntime: "Add runtime",
      notInstalled: "Not installed",
      installed: "Installed",
      tabOverview: "Overview",
      tabAccounts: "Accounts",
      tabModels: "Models",
      tabConfig: "Config",
      tabQuickTest: "Quick Test",
      envStatus: "Environment & Status",
      recheck: "Recheck",
      install: "Install",
      update: "Update",
      status: "Status",
      account: "Account",
      usage: "Usage",
      more: "More",
      less: "Less",
      version: "Version",
      binaryPath: "Binary path",
      loginCommand: "Login command",
      signedIn: "Signed in",
      signedOut: "Signed out",
      notVerified: "Not verified (load models to check)",
      listAccount: "List account",
      history: "History",
      smartSort: "Smart sort",
      autoSwitch: "Auto switch",
      use: "Use",
      active: "Active",
      signIn: "Sign in",
      reSignIn: "Re-sign in",
      rename: "Add label",
      delete: "Delete",
      save: "Save",
      cancel: "Cancel",
      verify: "Verify",
      clear: "Clear",
      add: "Add",
      addAccount: "Add account",
      accountLabel: "Account label",
      switchImmediate: "Switch to this account immediately",
      saveCurrent: "Save current",
      lastActive: "Last active",
      noHistory: "No login history yet.",
      availableModels: "Available Models ({count})",
      refresh: "Refresh",
      refreshing: "Refreshing…",
      loading: "Loading…",
      back: "Back",
      openSignIn: "Open ↗",
      pasteTokenPlaceholder: "Paste code or callback URL…",
    },
    vi: {
      pageTitle: "Quản lý Agent Runtime",
      pageSubtitle: "Quản lý CLI agent, tài khoản và hạn mức sử dụng trên máy.",
      scanningRuntimes: "Đang quét các agent runtime đã cài…",
      checkingAgents: "Đang kiểm tra… ({done}/{total})",
      customAcpTitle: "ACP tuỳ chỉnh",
      customAcpSub: "Đăng ký thêm bất kỳ CLI nào hỗ trợ chuẩn ACP.",
      addRuntime: "Thêm runtime",
      notInstalled: "Chưa cài đặt",
      installed: "Đã cài đặt",
      tabOverview: "Tổng quan",
      tabAccounts: "Tài khoản",
      tabModels: "Models",
      tabConfig: "Cấu hình",
      tabQuickTest: "Chạy thử",
      envStatus: "Trạng thái & Môi trường",
      recheck: "Kiểm tra lại",
      install: "Cài đặt",
      update: "Cập nhật",
      status: "Trạng thái",
      account: "Tài khoản",
      usage: "Hạn mức",
      more: "Chi tiết",
      less: "Thu gọn",
      version: "Phiên bản",
      binaryPath: "Đường dẫn CLI",
      loginCommand: "Lệnh đăng nhập",
      signedIn: "Đã đăng nhập",
      signedOut: "Chưa đăng nhập",
      notVerified: "Chưa xác thực (tải model để kiểm tra)",
      listAccount: "Danh sách",
      history: "Lịch sử",
      smartSort: "Tự sắp xếp",
      autoSwitch: "Tự chuyển acc",
      use: "Dùng",
      active: "Đang dùng",
      signIn: "Đăng nhập",
      reSignIn: "Đăng nhập lại",
      rename: "Thêm nhãn",
      delete: "Xoá",
      save: "Lưu",
      cancel: "Huỷ",
      verify: "Xác nhận",
      clear: "Xoá lịch sử",
      add: "Thêm",
      addAccount: "Thêm tài khoản",
      accountLabel: "Tên tài khoản",
      switchImmediate: "Chuyển sang tài khoản này ngay",
      saveCurrent: "Lưu acc hiện tại",
      lastActive: "Hoạt động gần nhất",
      noHistory: "Chưa có lịch sử đăng nhập.",
      availableModels: "Danh sách Model ({count})",
      refresh: "Làm mới",
      refreshing: "Đang tải…",
      loading: "Đang tải…",
      back: "Quay lại",
      openSignIn: "Mở link ↗",
      pasteTokenPlaceholder: "Dán mã xác thực hoặc callback URL…",
    },
  };

  function detectInitialLang() {
    const q = urlParams.get("lang");
    if (q === "vi" || q === "en") return q;
    const saved = localStorage.getItem("agent-runtime-lang");
    if (saved === "vi" || saved === "en") return saved;
    return (navigator.language || "").toLowerCase().startsWith("vi") ? "vi" : "en";
  }

  function t(key, vars = null) {
    const dict = I18N[state.lang] || I18N.en;
    let text = dict[key] ?? I18N.en[key] ?? key;
    if (vars) {
      for (const [k, v] of Object.entries(vars)) {
        text = text.replace(`{${k}}`, String(v));
      }
    }
    return text;
  }

  function applyStaticI18n() {
    const titleEl = document.getElementById("page-title");
    const subEl = document.getElementById("page-subtitle");
    const langLabelEl = document.getElementById("header-lang-label");
    const langSelectEl = document.getElementById("header-lang-select");
    if (titleEl) titleEl.textContent = t("pageTitle");
    if (subEl) subEl.textContent = t("pageSubtitle");
    if (langLabelEl) {
      langLabelEl.textContent = state.lang === "vi" ? "Ngôn ngữ" : "Language";
    }
    if (langSelectEl) {
      langSelectEl.value = state.lang;
    }
    const updateBtn = document.getElementById("header-update-btn");
    if (updateBtn && !updateBtn.dataset.updateVersion) {
      updateBtn.textContent = state.lang === "vi" ? "Kiểm tra cập nhật" : "Check for Updates";
    }
    const aboutBtn = document.getElementById("header-about-btn");
    if (aboutBtn) {
      aboutBtn.textContent = state.lang === "vi" ? "Giới thiệu" : "About";
    }
    const logoutBtn = document.getElementById("header-logout-btn");
    if (logoutBtn) {
      logoutBtn.textContent = state.lang === "vi" ? "Đăng xuất" : "Sign out";
    }
    const authTitle = document.getElementById("auth-modal-title");
    if (authTitle) authTitle.textContent = state.lang === "vi" ? "Đăng nhập" : "Sign in";
    const authPwLabel = document.getElementById("auth-password-label");
    if (authPwLabel) authPwLabel.textContent = state.lang === "vi" ? "Mật khẩu" : "Password";
    const authPwInput = document.getElementById("auth-password-input");
    if (authPwInput) authPwInput.placeholder = state.lang === "vi" ? "Nhập mật khẩu…" : "Enter password…";
    const authCodeLabel = document.getElementById("auth-passcode-label");
    if (authCodeLabel) authCodeLabel.textContent = state.lang === "vi" ? "Mã xác thực (Authenticator)" : "Authenticator code";
    const authLabel = document.getElementById("auth-token-label");
    if (authLabel) authLabel.textContent = "Access token";
    const authInput = document.getElementById("auth-token-input");
    if (authInput) authInput.placeholder = state.lang === "vi" ? "Dán access token…" : "Paste access token…";
    const authSubmit = document.getElementById("auth-submit-btn");
    if (authSubmit && !authSubmit.disabled) {
      authSubmit.textContent = state.lang === "vi" ? "Đăng nhập" : "Sign in";
    }
    const settingsTitle = document.getElementById("settings-modal-title");
    if (settingsTitle) settingsTitle.textContent = state.lang === "vi" ? "Cài đặt" : "Settings";
    const sidebarSettingsLabel = document.getElementById("sidebar-settings-label");
    if (sidebarSettingsLabel) sidebarSettingsLabel.textContent = state.lang === "vi" ? "Cài đặt" : "Settings";
    const sidebarAcpLabel = document.getElementById("sidebar-acp-label");
    if (sidebarAcpLabel) sidebarAcpLabel.textContent = t("customAcpTitle");
    const settingsBackLabel = document.getElementById("settings-back-label");
    if (settingsBackLabel) settingsBackLabel.textContent = t("pageTitle");
    const openSettingsBtn = document.getElementById("open-settings-btn");
    if (openSettingsBtn) {
      openSettingsBtn.title = state.lang === "vi" ? "Cài đặt" : "Settings";
      openSettingsBtn.setAttribute("aria-label", state.lang === "vi" ? "Cài đặt" : "Settings");
    }
    const secRemote = document.getElementById("settings-sec-remote");
    if (secRemote) secRemote.textContent = state.lang === "vi" ? "Truy cập từ xa" : "Remote Access";
    const secGeneral = document.getElementById("settings-sec-general");
    if (secGeneral) secGeneral.textContent = state.lang === "vi" ? "Giao diện & Ứng dụng" : "General & App";
    const svcLbl = document.getElementById("tunnel-service-label");
    if (svcLbl) svcLbl.textContent = state.lang === "vi" ? "Tailscale Service (tuỳ chọn)" : "Tailscale Service (optional)";
    const svcHint = document.getElementById("tunnel-service-hint");
    if (svcHint) {
      svcHint.innerHTML = state.lang === "vi"
        ? "Để trống để dùng tên miền Tailscale của máy, hoặc nhập service như <code>svc:ar</code>."
        : "Leave blank for this device's Tailscale hostname, or enter a service like <code>svc:ar</code>.";
    }
    const svcInput = document.getElementById("tunnel-service-input");
    if (svcInput) svcInput.placeholder = state.lang === "vi" ? "vd: svc:ar (để trống = tên máy)" : "e.g. svc:ar (blank = device hostname)";
    const svcSaveBtn = document.getElementById("tunnel-save-btn");
    if (svcSaveBtn && !svcSaveBtn.disabled) svcSaveBtn.textContent = t("save");
    const verLbl = document.getElementById("about-version-label");
    if (verLbl) verLbl.textContent = state.lang === "vi" ? "Phiên bản" : "Version";
    const repoLbl = document.getElementById("about-repo-label");
    if (repoLbl) repoLbl.textContent = state.lang === "vi" ? "Mã nguồn" : "Repository";
    document.querySelectorAll("button[data-set-lang]").forEach((btn) => {
      btn.classList.toggle("active", btn.dataset.setLang === state.lang);
    });
    updateHeaderTunnelUI();
    document.title = t("pageTitle");
  }

  let headerTunnelState = { running: false, url: "", service: "", installed: true, busy: false };

  function updateHeaderTunnelUI() {
    const toggle = document.getElementById("settings-ts-toggle");
    const sub = document.getElementById("settings-ts-status-sub");
    const urlRow = document.getElementById("settings-ts-url-row");
    const urlLink = document.getElementById("settings-ts-url-link");
    const isVi = state.lang === "vi";
    if (toggle) {
      toggle.checked = Boolean(headerTunnelState.running);
      toggle.disabled = Boolean(headerTunnelState.busy || !headerTunnelState.installed);
    }
    if (sub) {
      if (headerTunnelState.busy) {
        sub.innerHTML = `${spinnerHtml()}<span>${esc(isVi ? "Đang cập nhật…" : "Updating…")}</span>`;
      } else if (!headerTunnelState.installed) {
        sub.textContent = isVi ? "Chưa cài Tailscale CLI" : "Tailscale CLI not installed";
      } else if (headerTunnelState.running) {
        sub.innerHTML = `<span class="active-dot" aria-hidden="true"></span><span>${esc(isVi ? "Đang bật · tailnet only" : "Active · tailnet only")}</span>`;
      } else {
        sub.textContent = isVi ? "Đang tắt · chỉ truy cập cục bộ" : "Off · local access only";
      }
    }
    const hasURL = Boolean(headerTunnelState.running && headerTunnelState.url);
    if (urlRow) urlRow.classList.toggle("hidden", !hasURL);
    if (urlLink && hasURL) {
      urlLink.href = headerTunnelState.url;
      urlLink.textContent = headerTunnelState.url;
    }
    const tsBadge = document.getElementById("sidebar-ts-badge");
    if (tsBadge) {
      tsBadge.classList.toggle("hidden", !headerTunnelState.running);
      if (headerTunnelState.url) tsBadge.title = headerTunnelState.url;
    }
  }

  function setLang(next) {
    state.lang = next === "vi" ? "vi" : "en";
    localStorage.setItem("agent-runtime-lang", state.lang);
    applyStaticI18n();
    if (state.selectedId) renderDetail();
    else renderList();
  }

  const state = {
    lang: detectInitialLang(),
    runtimes: [],
    runtimeOrder: [],
    loadingRuntimes: false,
    activeLoadAbort: null,
    selectedId: null,
    selection: null,
    allowToggle: Boolean(scopedAppId),
    scopedApp: scopedAppId,
    modelsByRuntime: new Map(),
    profilesByRuntime: new Map(),
    historyByRuntime: new Map(),
    loadingModels: new Set(),
    refreshingProfiles: new Set(),
    pendingActions: new Set(),
    pendingLabels: new Map(),
    limitsExpandedByRuntime: new Set(),
    showAddProfile: false,
    editingProfileId: null,
    openMenuProfileId: null,
    loginProfileId: null,
    pendingNewProfile: null,
    addAccountModal: null,
    detailTab: "accounts",
    accountsSubTab: "list",
    activeTestAbort: null,
    activeLoginAbort: null,
    activeLoginId: null,
    activeLoginDelayTimer: null,
    activeLoginDelayCancel: null,
    loginRunSeq: 0,
    loginAuthUrl: "",
    loginInitialClipboard: "",
    loginLastAutoClip: "",
    applyActiveLoginToken: null,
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
  function inferToastTone(msg) {
    const s = String(msg || "").toLowerCase();
    if (/fail|error|invalid|unauthoriz|unable|cannot|lỗi|không thể|thất bại|legacy|incompatible|hết hạn|từ chối/.test(s)) {
      return "error";
    }
    if (/saved|enabled|copied|switched|updated|rechecked|created|đã lưu|đã bật|đã copy|đã sao chép|đã chuyển|đã mới nhất|đã tải/.test(s)) {
      return "success";
    }
    return "info";
  }
  function hideToast() {
    clearTimeout(toastTimer);
    toastEl.classList.remove("show");
  }
  toastEl?.addEventListener("click", hideToast);
  function showToast(msg, tone) {
    if (!toastEl || !msg) return;
    const resolvedTone = tone || inferToastTone(msg);
    toastEl.classList.remove("hidden", "toast-info", "toast-success", "toast-error");
    toastEl.classList.add(`toast-${resolvedTone}`);
    toastEl.innerHTML = `<span class="toast-dot" aria-hidden="true"></span><span class="toast-text">${esc(msg)}</span>`;
    requestAnimationFrame(() => toastEl.classList.add("show"));
    clearTimeout(toastTimer);
    const duration = resolvedTone === "error" ? 4200 : 2600;
    toastTimer = setTimeout(hideToast, duration);
  }

  function esc(str) {
    return String(str ?? "")
      .replaceAll("&", "&amp;")
      .replaceAll("<", "&lt;")
      .replaceAll(">", "&gt;")
      .replaceAll('"', "&quot;");
  }

  function spinnerHtml() {
    return `<span class="spinner-inline" aria-hidden="true"></span>`;
  }

  function refreshIconSvg(spinning = false) {
    if (spinning) {
      return `<svg class="icon-spin" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
        <circle cx="12" cy="12" r="9" opacity="0.22" />
        <path d="M21 12a9 9 0 0 0-9-9" />
      </svg>`;
    }
    return `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="M21 12a9 9 0 1 1-2.64-6.36" />
      <polyline points="21 3 21 9 15 9" />
    </svg>`;
  }

  function downloadIconSvg() {
    return `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
      <polyline points="7 10 12 15 17 10" />
      <line x1="12" y1="15" x2="12" y2="3" />
    </svg>`;
  }

  function trashIconSvg() {
    return `<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <polyline points="3 6 5 6 21 6" />
      <path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" />
      <path d="M10 11v6M14 11v6" />
      <path d="M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2" />
    </svg>`;
  }

  function clockIconSvg() {
    return `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <circle cx="12" cy="12" r="9" />
      <polyline points="12 7 12 12 15.5 14" />
    </svg>`;
  }

  function listIconSvg() {
    return `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <line x1="8" y1="6" x2="21" y2="6" />
      <line x1="8" y1="12" x2="21" y2="12" />
      <line x1="8" y1="18" x2="21" y2="18" />
      <circle cx="4" cy="6" r="1" fill="currentColor" stroke="none" />
      <circle cx="4" cy="12" r="1" fill="currentColor" stroke="none" />
      <circle cx="4" cy="18" r="1" fill="currentColor" stroke="none" />
    </svg>`;
  }

  function slidersIconSvg() {
    return `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <line x1="4" y1="7" x2="20" y2="7" />
      <circle cx="9" cy="7" r="2.2" fill="var(--surface)" />
      <line x1="4" y1="17" x2="20" y2="17" />
      <circle cx="15" cy="17" r="2.2" fill="var(--surface)" />
    </svg>`;
  }

  function setButtonPending(btn, label) {
    if (!btn) return () => {};
    const origHtml = btn.innerHTML;
    const origDisabled = btn.disabled;
    btn.disabled = true;
    btn.innerHTML = `${spinnerHtml()}${esc(label)}`;
    return () => {
      btn.disabled = origDisabled;
      btn.innerHTML = origHtml;
    };
  }

  function isPending(key) {
    return state.pendingActions.has(key);
  }

  function setPending(key, label = "") {
    state.pendingActions.add(key);
    if (label) state.pendingLabels.set(key, label);
    else state.pendingLabels.delete(key);
  }

  function clearPending(key) {
    state.pendingActions.delete(key);
    state.pendingLabels.delete(key);
  }

  let gradSeq = 0;
  function brandIcon(id) {
    switch (id) {
      case "claude-code-cli":
        return `<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
          <path fill="#D97757" d="M4.709 15.955l4.72-2.647.08-.23-.08-.128H9.2l-.79-.048-2.698-.073-2.339-.097-2.266-.122-.571-.121L0 11.784l.055-.352.48-.321.686.06 1.52.103 2.278.158 1.652.097 2.449.255h.389l.055-.157-.134-.098-.103-.097-2.358-1.596-2.552-1.688-1.336-.972-.724-.491-.364-.462-.158-1.008.656-.722.881.06.225.061.893.686 1.908 1.476 2.491 1.833.365.304.145-.103.019-.073-.164-.274-1.355-2.446-1.446-2.49-.644-1.032-.17-.619a2.97 2.97 0 01-.104-.729L6.283.134 6.696 0l.996.134.42.364.62 1.414 1.002 2.229 1.555 3.03.456.898.243.832.091.255h.158V9.01l.128-1.706.237-2.095.23-2.695.08-.76.376-.91.747-.492.584.28.48.685-.067.444-.286 1.851-.559 2.903-.364 1.942h.212l.243-.242.985-1.306 1.652-2.064.73-.82.85-.904.547-.431h1.033l.76 1.129-.34 1.166-1.064 1.347-.881 1.142-1.264 1.7-.79 1.36.073.11.188-.02 2.856-.606 1.543-.28 1.841-.315.833.388.091.395-.328.807-1.969.486-2.309.462-3.439.813-.042.03.049.061 1.549.146.662.036h1.622l3.02.225.79.522.474.638-.079.485-1.215.62-1.64-.389-3.829-.91-1.312-.329h-.182v.11l1.093 1.068 2.006 1.81 2.509 2.33.127.578-.322.455-.34-.049-2.205-1.657-.851-.747-1.926-1.62h-.128v.17l.444.649 2.345 3.521.122 1.08-.17.353-.608.213-.668-.122-1.374-1.925-1.415-2.167-1.143-1.943-.14.08-.674 7.254-.316.37-.729.28-.607-.461-.322-.747.322-1.476.389-1.924.315-1.53.286-1.9.17-.632-.012-.042-.14.018-1.434 1.967-2.18 2.945-1.726 1.845-.414.164-.717-.37.067-.662.401-.589 2.388-3.036 1.44-1.882.93-1.086-.006-.158h-.055L4.132 18.56l-1.13.146-.487-.456.061-.746.231-.243 1.908-1.312-.006.006z"/>
        </svg>`;
      case "codex-cli":
        return `<svg viewBox="0 0 24 24" width="23" height="23" aria-hidden="true">
          <path fill="#f4f4f5" fill-rule="evenodd" d="M9.205 8.658v-2.26c0-.19.072-.333.238-.428l4.543-2.616c.619-.357 1.356-.523 2.117-.523 2.854 0 4.662 2.212 4.662 4.566 0 .167 0 .357-.024.547l-4.71-2.759a.797.797 0 00-.856 0l-5.97 3.473zm10.609 8.8V12.06c0-.333-.143-.57-.429-.737l-5.97-3.473 1.95-1.118a.433.433 0 01.476 0l4.543 2.617c1.309.76 2.189 2.378 2.189 3.948 0 1.808-1.07 3.473-2.76 4.163zM7.802 12.703l-1.95-1.142c-.167-.095-.239-.238-.239-.428V5.899c0-2.545 1.95-4.472 4.591-4.472 1 0 1.927.333 2.712.928L8.23 5.067c-.285.166-.428.404-.428.737v6.898zM12 15.128l-2.795-1.57v-3.33L12 8.658l2.795 1.57v3.33L12 15.128zm1.796 7.23c-1 0-1.927-.332-2.712-.927l4.686-2.712c.285-.166.428-.404.428-.737v-6.898l1.974 1.142c.167.095.238.238.238.428v5.233c0 2.545-1.974 4.472-4.614 4.472zm-5.637-5.303l-4.544-2.617c-1.308-.761-2.188-2.378-2.188-3.948A4.482 4.482 0 014.21 6.327v5.423c0 .333.143.571.428.738l5.947 3.449-1.95 1.118a.432.432 0 01-.476 0zm-.262 3.9c-2.688 0-4.662-2.021-4.662-4.519 0-.19.024-.38.047-.57l4.686 2.71c.286.167.571.167.856 0l5.97-3.448v2.26c0 .19-.07.333-.237.428l-4.543 2.616c-.619.357-1.356.523-2.117.523zm5.899 2.83a5.947 5.947 0 005.827-4.756C22.287 18.339 24 15.84 24 13.296c0-1.665-.713-3.282-1.998-4.448.119-.5.19-.999.19-1.498 0-3.401-2.759-5.947-5.946-5.947-.642 0-1.26.095-1.88.31A5.962 5.962 0 0010.205 0a5.947 5.947 0 00-5.827 4.757C1.713 5.447 0 7.945 0 10.49c0 1.666.713 3.283 1.998 4.448-.119.5-.19 1-.19 1.499 0 3.401 2.759 5.946 5.946 5.946.642 0 1.26-.095 1.88-.309a5.96 5.96 0 004.162 1.713z"/>
        </svg>`;
      case "opencode-cli":
        return `<svg viewBox="0 0 600 600" width="22" height="22" aria-hidden="true">
          <g fill-rule="evenodd">
            <path fill="#71717a" d="M420 480H180V240h240z"/>
            <path fill="#f4f4f5" d="M420 120H180v360h240zm120 480H60V0h480z"/>
          </g>
        </svg>`;
      case "antigravity-cli": {
        const gid = `agy-grad-${++gradSeq}`;
        return `<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
          <defs>
            <linearGradient id="${gid}" x1="10%" y1="90%" x2="90%" y2="10%">
              <stop offset="0%" stop-color="#3186FF"/>
              <stop offset="38%" stop-color="#00B95C"/>
              <stop offset="68%" stop-color="#FBBC04"/>
              <stop offset="100%" stop-color="#FC413D"/>
            </linearGradient>
          </defs>
          <path fill="url(#${gid})" d="M21.751 22.607c1.34 1.005 3.35.335 1.508-1.508C17.73 15.74 18.904 1 12.037 1 5.17 1 6.342 15.74.815 21.1c-2.01 2.009.167 2.511 1.507 1.506 5.192-3.517 4.857-9.714 9.715-9.714 4.857 0 4.522 6.197 9.714 9.715z"/>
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
    const ver = rt.version ? `v${rt.version}` : "Installed";
    if (hasDiagnostic(rt, "runtime-incompatible")) {
      return { text: `${ver} · Incompatible`, warn: true };
    }
    if (hasDiagnostic(rt, "signed-out")) {
      return { text: `${ver} · Signed out`, warn: true };
    }
    return {
      text: ver,
      warn: false,
    };
  }

  function statusBadges(rt) {
    const badges = [];
    if (rt.updateAvailable) {
      badges.push(`<span class="pill">Update</span>`);
    }
    if (hasDiagnostic(rt, "signed-out")) {
      badges.push(`<span class="pill pill-warn">Signed out</span>`);
    }
    if (rt.isPlugin) {
      badges.push(`<span class="pill">ACP</span>`);
    }
    return badges.join("");
  }

  function formatResetTime(resetsAt) {
    if (!resetsAt || resetsAt <= 0) return { short: "", full: "" };
    const d = new Date(resetsAt * 1000);
    if (Number.isNaN(d.getTime())) return { short: "", full: "" };
    const now = new Date();
    const diffSec = Math.floor((d.getTime() - now.getTime()) / 1000);
    const displayDate = new Date(Math.ceil(resetsAt / 60) * 60 * 1000);

    const dd = String(displayDate.getDate()).padStart(2, "0");
    const mm = String(displayDate.getMonth() + 1).padStart(2, "0");
    const hh = String(displayDate.getHours()).padStart(2, "0");
    const mi = String(displayDate.getMinutes()).padStart(2, "0");
    const formatted = state.lang === "vi"
      ? `${dd}/${mm} ${hh}:${mi}`
      : displayDate.toLocaleString("en-US", {
          month: "short",
          day: "numeric",
          hour: "2-digit",
          minute: "2-digit",
          hour12: false,
        });

    if (diffSec <= 0) {
      return {
        short: state.lang === "vi" ? "đã làm mới" : "refreshed",
        full: state.lang === "vi" ? `Đã làm mới lúc ${formatted}` : `Refreshed at ${formatted}`,
      };
    }
    return {
      short: `reset ${formatted}`,
      full: state.lang === "vi" ? `Làm mới lúc ${formatted}` : `Resets at ${formatted}`,
    };
  }

  function isSplitViewport() {
    return typeof window !== "undefined" && window.matchMedia && window.matchMedia("(min-width: 768px)").matches;
  }

  function isDesktopViewport() {
    return typeof window !== "undefined" && window.matchMedia && window.matchMedia("(min-width: 1024px)").matches;
  }

  function normalizeLimitLabel(l) {
    return (l.label || l.id || "Limit").replace(/^3P\b/i, "Claude");
  }

  function isLimitUnavailable(l) {
    return limitPct(l) === 0 && (!l.resetsAt || l.resetsAt <= 0);
  }

  // A window whose reset time has passed has refilled, even if the cached probe predates the reset.
  function limitExpired(l) {
    return Boolean(l.resetsAt && l.resetsAt > 0 && l.resetsAt * 1000 <= Date.now());
  }

  function limitPct(l) {
    if (limitExpired(l)) return 0;
    return Math.max(0, Math.min(100, Math.round(l.usedPercent || 0)));
  }

  function renderLimits(limits, { showReset = false, runtimeId = null } = {}) {
    if (!limits || !limits.length) return "";
    const activeLimits = limits.filter((l) => !isLimitUnavailable(l));
    if (!activeLimits.length) return "";
    const expanded = Boolean(runtimeId && state.limitsExpandedByRuntime.has(runtimeId));
    const moreCount = activeLimits.length - 2;
    const toggleLabel = expanded
      ? t("less")
      : state.lang === "vi"
        ? `+${moreCount} hạn mức`
        : `+${moreCount} more`;
    const toggleBtn =
      activeLimits.length > 2 && runtimeId
        ? `<button type="button" class="limits-toggle-btn ${expanded ? "expanded" : ""}" data-toggle-limits="${esc(runtimeId)}" aria-expanded="${expanded}" aria-label="${expanded ? "Show fewer limits" : `Show ${moreCount} more limits`}" title="${expanded ? "Show less" : `Show ${moreCount} more`}">
            <span class="limits-toggle-label">${esc(toggleLabel)}</span>
            <svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>
          </button>`
        : "";
    return `<div class="limits-stack ${expanded ? "is-expanded" : ""}">
      ${activeLimits
        .map((l, idx) => {
          const pct = limitPct(l);
          const label = normalizeLimitLabel(l);
          const reset = formatResetTime(l.resetsAt);
          const resetHtml =
            showReset && reset.short
              ? `<span class="limit-reset" title="${esc(reset.full)}">${esc(reset.short)}</span>`
              : "";
          const extraClass = idx >= 2 ? " limit-extra" : "";
          return `<div class="limit-item ${showReset ? "with-reset" : ""}${extraClass}" ${reset.full ? `title="${esc(reset.full)}"` : ""}>
            <span>${esc(label)}</span>
            <div class="limit-bar"><div class="limit-fill ${fanToneClass(pct)}" style="width:${pct}%"></div></div>
            <span class="limit-pct">${pct}%</span>
            ${resetHtml}
          </div>`;
        })
        .join("")}
      ${toggleBtn}
    </div>`;
  }

  function shortLimitTag(l) {
    const raw = `${l.label || ""} ${l.id || ""}`.toLowerCase();
    if (raw.includes("5h") || raw.includes("five_hour") || raw.includes("5-hour") || (l.windowMinutes && l.windowMinutes <= 360)) {
      return "5h";
    }
    if (raw.includes("7d") || raw.includes("week") || raw.includes("seven_day") || (l.windowMinutes && l.windowMinutes >= 1440 && l.windowMinutes <= 10800)) {
      return "7d";
    }
    if (raw.includes("month") || (l.windowMinutes && l.windowMinutes > 10800)) {
      return "30d";
    }
    return (l.label || l.id || "").slice(0, 4);
  }

  function fanToneClass(pct) {
    if (pct >= 95) return "crit";
    if (pct >= 75) return "high";
    return "ok";
  }

  function renderUsageFan(limits) {
    if (!limits || !limits.length) return `<div class="row-usage-empty">—</div>`;
    const active = limits.slice(0, 2);

    const tooltip = active
      .map((l) => {
        const pct = limitPct(l);
        const reset = formatResetTime(l.resetsAt);
        return `${l.label || l.id}: ${pct}%${reset.short ? ` (${reset.short})` : ""}`;
      })
      .join("\n");

    if (active.length === 1) {
      const l = active[0];
      const pct = limitPct(l);
      const tag = shortLimitTag(l);
      const fullLen = 72.26; // pi * 23
      const filled = ((pct / 100) * fullLen).toFixed(2);
      const tone = fanToneClass(pct);
      return `<div class="usage-fan" title="${esc(tooltip)}">
        <svg class="usage-fan-svg" viewBox="0 0 64 36" width="60" height="32" aria-hidden="true">
          <path class="fan-track" d="M 9 30 A 23 23 0 0 1 55 30" />
          ${pct > 0 ? `<path class="fan-fill ${tone}" d="M 9 30 A 23 23 0 0 1 55 30" stroke-dasharray="${filled} ${fullLen}" />` : ""}
        </svg>
        <div class="usage-fan-labels single">
          <span class="fan-val"><strong>${pct}%</strong><em>${esc(tag)}</em></span>
        </div>
      </div>`;
    }

    // Two-half fan: left half = 7d / longer window, right half = 5h / shorter window
    const isLong = (l) => {
      const raw = `${l.label || ""} ${l.id || ""}`.toLowerCase();
      return (l.windowMinutes && l.windowMinutes >= 1440) || raw.includes("7d") || raw.includes("week") || raw.includes("month");
    };
    let left = active[0];
    let right = active[1];
    if (!isLong(left) && isLong(right)) {
      left = active[1];
      right = active[0];
    }

    const leftPct = limitPct(left);
    const rightPct = limitPct(right);
    const leftTag = shortLimitTag(left);
    const rightTag = shortLimitTag(right);
    const halfLen = 31.31; // 78 deg arc at r=23, leaving a clean top gap even with round linecaps
    const leftFilled = ((leftPct / 100) * halfLen).toFixed(2);
    const rightFilled = ((rightPct / 100) * halfLen).toFixed(2);

    return `<div class="usage-fan" title="${esc(tooltip)}">
      <svg class="usage-fan-svg" viewBox="0 0 64 36" width="60" height="32" aria-hidden="true">
        <path class="fan-track" d="M 9 30 A 23 23 0 0 1 27.22 7.5" />
        ${leftPct > 0 ? `<path class="fan-fill ${fanToneClass(leftPct)}" d="M 9 30 A 23 23 0 0 1 27.22 7.5" stroke-dasharray="${leftFilled} ${halfLen}" />` : ""}
        <path class="fan-track" d="M 55 30 A 23 23 0 0 0 36.78 7.5" />
        ${rightPct > 0 ? `<path class="fan-fill ${fanToneClass(rightPct)}" d="M 55 30 A 23 23 0 0 0 36.78 7.5" stroke-dasharray="${rightFilled} ${halfLen}" />` : ""}
      </svg>
      <div class="usage-fan-labels">
        <span class="fan-val"><strong>${leftPct}%</strong><em>${esc(leftTag)}</em></span>
        <span class="fan-val"><strong>${rightPct}%</strong><em>${esc(rightTag)}</em></span>
      </div>
    </div>`;
  }

  function runtimeHealthInfo(rt) {
    const isVi = state.lang === "vi";
    if (!rt.installed) {
      return { tone: "idle", label: isVi ? "Chưa cài đặt" : "Not installed" };
    }
    if (hasDiagnostic(rt, "runtime-incompatible")) {
      return { tone: "warn", label: isVi ? "Không tương thích" : "Incompatible" };
    }
    if (hasDiagnostic(rt, "signed-out") || rt.auth?.status === "signed-out") {
      return { tone: "warn", label: isVi ? "Chưa đăng nhập" : "Signed out" };
    }
    const primaryLimits = (rt.limits || []).filter((l) => !isLimitUnavailable(l)).slice(0, 2);
    if (!primaryLimits.length) {
      return { tone: "idle", label: isVi ? "Không giới hạn" : "Unlimited", maxPct: null };
    }
    const maxPct = Math.max(...primaryLimits.map((l) => limitPct(l)));
    if (maxPct >= 95) {
      return { tone: "crit", label: isVi ? "Hết hạn mức" : "Limit reached", maxPct };
    }
    if (maxPct >= 75) {
      return { tone: "warn", label: isVi ? "Sắp đầy" : "Near limit", maxPct };
    }
    return { tone: "ok", label: isVi ? "Sẵn sàng" : "Ready", maxPct };
  }

  function runtimeSignedInDotTone(rt) {
    if (!rt.installed || hasDiagnostic(rt, "runtime-incompatible") || hasDiagnostic(rt, "signed-out") || rt.auth?.status !== "signed-in") {
      return null;
    }
    const health = runtimeHealthInfo(rt);
    return health.tone === "crit" ? "crit" : health.tone === "warn" ? "warn" : "ok";
  }

  function renderHealthPill(rt) {
    const info = runtimeHealthInfo(rt);
    const hasDot = info.tone !== "idle";
    return `<span class="health-pill health-pill-${info.tone}">${hasDot ? `<span class="health-pill-dot" aria-hidden="true"></span>` : ""}${esc(info.label)}</span>`;
  }

  function getSortedRuntimes() {
    const availabilityRank = (rt) => {
      if (!rt.installed) return 2;
      if (hasDiagnostic(rt, "runtime-incompatible")) return 1;
      return 0;
    };
    return [...state.runtimes].sort((a, b) => {
      const rankDiff = availabilityRank(a) - availabilityRank(b);
      if (rankDiff !== 0) return rankDiff;
      return String(a.name || a.id).localeCompare(String(b.name || b.id), undefined, { sensitivity: "base" });
    });
  }

  function renderList() {
    const sortedRuntimes = getSortedRuntimes();
    const rows = sortedRuntimes.map((rt) => {
      const sub = statusSubtitle(rt);
      const incompatible = hasDiagnostic(rt, "runtime-incompatible");
      const canToggle = rt.installed && !incompatible;
      const isSignedIn = rt.installed && !hasDiagnostic(rt, "signed-out") && rt.auth?.status !== "signed-out";
      const accountLabel = isSignedIn ? (rt.activeProfileLabel || rt.auth?.account || "") : "";
      const toggleHtml = state.allowToggle
        ? `<label class="switch" title="${canToggle ? "Enable or disable runtime for this app" : "Runtime unavailable"}" data-no-nav="1">
            <input type="checkbox" data-toggle-id="${esc(rt.id)}" ${rt.enabled ? "checked" : ""} ${canToggle ? "" : "disabled"} />
            <span class="slider"></span>
          </label>`
        : "";
      const health = runtimeHealthInfo(rt);
      const primaryPct = health.maxPct != null ? health.maxPct : null;
      const dotTone = runtimeSignedInDotTone(rt);
      const isSelectedRow = state.selectedId === rt.id;
      const profCount = Math.max(Number(rt.profilesCount || 0), (rt.profiles || []).length, isSignedIn ? 1 : 0);
      const activeLimits = isSignedIn ? (rt.limits || []).filter((l) => !isLimitUnavailable(l)).slice(0, 2) : [];
      const bentoLimitsHtml = activeLimits.length
        ? `<div class="bento-card-limits">
            ${activeLimits
              .map((l) => {
                const pct = limitPct(l);
                const lbl = normalizeLimitLabel(l);
                const reset = formatResetTime(l.resetsAt);
                return `<div class="bento-limit-row">
                  <div class="bento-limit-head">
                    <span class="bento-limit-label">${esc(lbl)}</span>
                    <span class="bento-limit-meta">
                      ${reset.short ? `<span class="bento-limit-reset">${esc(reset.short)}</span>` : ""}
                      <strong class="bento-limit-pct">${pct}%</strong>
                    </span>
                  </div>
                  <div class="limit-bar"><div class="limit-fill ${fanToneClass(pct)}" style="width:${pct}%"></div></div>
                </div>`;
              })
              .join("")}
          </div>`
        : `<div class="bento-card-limits bento-card-limits-empty">${esc(
            !isSignedIn
              ? (state.lang === "vi" ? "Chưa đăng nhập tài khoản" : "No signed-in account")
              : (state.lang === "vi" ? "Không có giới hạn quota theo phiên" : "No session quota limits")
          )}</div>`;

      return `<div class="runtime-row bento-tone-${health.tone} ${state.allowToggle ? "" : "no-toggle"} ${isSelectedRow ? "is-selected" : ""}" role="listitem" data-runtime-id="${esc(rt.id)}">
        <div class="bento-card-top">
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
          <div class="bento-status-wrap">${renderHealthPill(rt)}</div>
          <div class="sidebar-metric">
            ${primaryPct != null ? `<span class="sidebar-pct">${primaryPct}%</span>` : ""}
            ${dotTone ? `<span class="sidebar-dot sidebar-dot-${dotTone}" aria-hidden="true"></span>` : ""}
          </div>
        </div>
        <div class="bento-card-meta">
          <span class="bento-account-email">${accountLabel ? esc(accountLabel) : (rt.auth?.billing === "provider" ? "API Key" : "—")}</span>
          <span class="bento-acc-badge">${profCount} acc</span>
        </div>
        ${bentoLimitsHtml}
      </div>`;
    });

    if (state.loadingRuntimes && state.runtimeOrder.length > state.runtimes.length) {
      const done = state.runtimes.length;
      const total = state.runtimeOrder.length;
      rows.push(`<div class="runtime-row scanning-row" role="listitem">
        <div class="row-subtitle"><span class="pending-pill">${spinnerHtml()}${esc(t("checkingAgents", { done, total }))}</span></div>
      </div>`);
    }

    rows.push(`<div id="open-acp-row" class="runtime-row footer-row" role="button" tabindex="0" aria-label="${esc(t("addRuntime"))}">
      <div class="row-left">
        <div class="brand-icon">${brandIcon("acp-plugin")}</div>
        <div class="row-info">
          <div class="row-title-line">
            <span class="row-title">${esc(t("customAcpTitle"))}</span>
          </div>
          <div class="row-subtitle">${esc(t("customAcpSub"))}</div>
        </div>
      </div>
      <div class="row-controls">
        <button id="open-acp-btn" class="btn btn-secondary btn-sm btn-icon-add" type="button" title="${esc(t("addRuntime"))}" aria-label="${esc(t("addRuntime"))}">
          <svg width="13" height="13" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path d="M8 3.25v9.5M3.25 8h9.5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/>
          </svg>
        </button>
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

    const acpRow = document.getElementById("open-acp-row");
    acpRow?.addEventListener("click", openAcpModal);
    acpRow?.addEventListener("keydown", (e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        openAcpModal();
      }
    });
    document.getElementById("open-acp-btn")?.addEventListener("click", (e) => {
      e.stopPropagation();
      openAcpModal();
    });
    updateDock();
  }

  function findRuntime(id) {
    return state.runtimes.find((r) => r.id === id);
  }

  function readNavHash() {
    const raw = (window.location.hash || "").replace(/^#\/?/, "");
    if (!raw) return { id: null, tab: "accounts" };
    const [idPart, tabPart] = raw.split("/");
    return {
      id: idPart ? decodeURIComponent(idPart) : null,
      tab: tabPart ? decodeURIComponent(tabPart) : "accounts",
    };
  }

  function writeNavHash(id, tab) {
    const nextHash = id
      ? `#${encodeURIComponent(id)}${tab && tab !== "accounts" ? `/${encodeURIComponent(tab)}` : ""}`
      : "";
    if (nextHash) {
      if (window.location.hash !== nextHash) {
        history.replaceState(null, "", nextHash);
      }
    } else if (window.location.hash) {
      history.replaceState(null, "", window.location.pathname + window.location.search);
    }
  }

  function openDetail(id, initialTab = "accounts") {
    stopActiveLogin();
    state.selectedId = id;
    state.showAddProfile = false;
    state.editingProfileId = null;
    state.openMenuProfileId = null;
    state.loginProfileId = null;
    state.addAccountModal = null;
    syncAddAccountModal();
    cleanupPendingNewProfile();
    state.detailTab = initialTab || "accounts";
    writeNavHash(id, state.detailTab);
    document.getElementById("settings-view")?.classList.add("hidden");
    document.getElementById("sidebar-settings-btn")?.classList.remove("active");
    if (isSplitViewport()) {
      listView.classList.remove("hidden");
    } else {
      listView.classList.add("hidden");
    }
    detailView.classList.remove("hidden");
    renderList();
    renderDetail();
    loadProfilesAndHistory(id, state.detailTab === "accounts");
    const rt = findRuntime(id);
    if (rt && rt.installed && !hasDiagnostic(rt, "runtime-incompatible") && rt.auth?.status === "signed-in") {
      if (!state.modelsByRuntime.has(id) && !state.loadingModels.has(id)) {
        loadModels(id, false);
      }
    }
  }

  function closeDetail() {
    stopActiveTest();
    stopActiveLogin();
    state.selectedId = null;
    state.showAddProfile = false;
    state.editingProfileId = null;
    state.openMenuProfileId = null;
    state.loginProfileId = null;
    state.addAccountModal = null;
    syncAddAccountModal();
    cleanupPendingNewProfile();
    state.detailTab = "accounts";
    writeNavHash(null, "accounts");
    detailView.classList.add("hidden");
    listView.classList.remove("hidden");
    renderList();
  }

  function formatTime(iso) {
    if (!iso) return "";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    return d.toLocaleString(undefined, {
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
    });
  }

  function formatCompactTime(iso) {
    if (!iso) return "";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    const diffMin = Math.floor((Date.now() - d.getTime()) / 60000);
    if (diffMin >= 0 && diffMin < 60) {
      return state.lang === "vi" ? `${Math.max(1, diffMin)}p trước` : `${Math.max(1, diffMin)}m ago`;
    }
    if (diffMin >= 60 && diffMin < 1440) {
      const h = Math.floor(diffMin / 60);
      return state.lang === "vi" ? `${h}g trước` : `${h}h ago`;
    }
    const dd = String(d.getDate()).padStart(2, "0");
    const mm = String(d.getMonth() + 1).padStart(2, "0");
    const hh = String(d.getHours()).padStart(2, "0");
    const mi = String(d.getMinutes()).padStart(2, "0");
    return `${dd}/${mm} ${hh}:${mi}`;
  }

  function eventBadge(ev) {
    switch (ev) {
      case "signed-in":
        return `<span class="pill pill-success">Signed in</span>`;
      case "signed-out":
        return `<span class="pill pill-warn">Signed out</span>`;
      case "profile-switched":
        return `<span class="pill">Switched</span>`;
      case "profile-created":
        return `<span class="pill">Created</span>`;
      case "profile-captured":
        return `<span class="pill pill-success">Saved</span>`;
      case "profile-deleted":
        return `<span class="pill pill-danger">Deleted</span>`;
      case "login-attempt":
        return `<span class="pill">Login</span>`;
      default:
        return `<span class="pill">${esc(ev)}</span>`;
    }
  }

  function renderAuthValue(auth) {
    const status = auth?.status || "unknown";
    let badge = `<span class="row-subtitle">${esc(t("notVerified"))}</span>`;
    if (status === "signed-in") {
      badge = `<span class="pill pill-success">${esc(t("signedIn"))}</span>`;
    } else if (status === "signed-out") {
      badge = `<span class="pill pill-warn">${esc(t("signedOut"))}</span>`;
    }
    const account = auth?.account ? `<span>${esc(auth.account)}</span> ` : "";
    const billing =
      auth?.billing && auth.billing !== "unknown"
        ? ` <span class="pill">${esc(auth.billing)}</span>`
        : "";
    return `${account}${badge}${billing}`;
  }

  function renderDetail() {
    const rt = findRuntime(state.selectedId);
    if (!rt) {
      if (state.loadingRuntimes) {
        detailView.innerHTML = `<button class="back-btn" id="detail-back-btn" type="button">← Back</button><div class="section-card"><div class="loading-row">Loading…</div></div>`;
        document.getElementById("detail-back-btn")?.addEventListener("click", closeDetail);
        return;
      }
      closeDetail();
      return;
    }
    const models = state.modelsByRuntime.get(rt.id) || [];
    const isLoadingModels = state.loadingModels.has(rt.id);
    const incompatible = hasDiagnostic(rt, "runtime-incompatible");
    const canToggle = rt.installed && !incompatible;
    const isSignedIn = rt.installed && !incompatible && rt.auth?.status === "signed-in";

    const canInstall = !rt.installed && Boolean(rt.installCommand);
    const canUpdate = rt.installed && Boolean(rt.updateCommand);
    const needsUpdate = rt.updateAvailable || incompatible;
    const actionLabel = canInstall ? "Install" : "Update";
    const actionCmd = canInstall ? rt.installCommand : rt.updateCommand;

    const diagsHtml = (rt.diagnostics || [])
      .map((d) => {
        const canQuickLogin = d.code === "signed-out" && rt.installed && Boolean(rt.loginCommand);
        return `<div class="diag-box">
          <div class="diag-head">
            <div><strong>${esc(d.code)}</strong>: ${esc(d.message)}</div>
            ${canQuickLogin ? `<button id="overview-login-btn" class="btn btn-primary btn-sm" type="button">${esc(t("signIn"))}</button>` : ""}
          </div>
          ${d.command ? `<code class="diag-cmd mono">${esc(d.command)}</code>` : ""}
        </div>`;
      })
      .join("");

    const installActionHtml =
      canInstall || canUpdate
        ? `<button id="install-runtime-btn" class="btn ${canInstall || needsUpdate ? "btn-primary" : "btn-secondary"} btn-sm btn-icon-sq" type="button" title="${esc(`${actionLabel}: ${actionCmd}`)}" aria-label="${esc(actionLabel)}">${downloadIconSvg()}</button>`
        : rt.installUrl
          ? `<a class="btn btn-secondary btn-sm" href="${esc(rt.installUrl)}" target="_blank" rel="noreferrer">Install guide</a>`
          : "";

    const isAutoModel = !rt.defaultModel;
    const autoModelRow = `<div class="model-item ${isAutoModel ? "selected" : ""}" data-select-model="" data-default-level="">
      <div>
        <div class="model-name">${isAutoModel ? `<span style="color:var(--accent)">✓</span>` : ""}Auto</div>
        <div class="model-id">Use CLI default model</div>
      </div>
      <div class="chip-row">
        ${isAutoModel ? `<span class="pill pill-success">Active</span>` : ""}
      </div>
    </div>`;

    const isSavingModel = isPending(`model:${rt.id}`);
    const modelsHtml = isLoadingModels
      ? `<div class="row-subtitle"><span class="pending-pill">${spinnerHtml()}Probing models from ${esc(rt.name)}…</span></div>`
      : models.length
        ? `<div class="model-list ${isSavingModel ? "is-pending" : ""}">
            ${autoModelRow}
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
        : `<div class="model-list ${isSavingModel ? "is-pending" : ""}">${autoModelRow}</div>`;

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

    const profStateForTabs = state.profilesByRuntime.get(rt.id);
    const profListForTabs = profStateForTabs?.profiles || rt.profiles || [];
    const activeProfForTabs = profStateForTabs?.activeProfileId || rt.activeProfileId || "default";
    const accountCount = profListForTabs.length + (profListForTabs.length === 0 || activeProfForTabs === "default" ? 1 : 0);

    const tabs = [
      { id: "accounts", label: t("tabAccounts"), count: accountCount },
    ];
    if (isSignedIn) {
      tabs.push(
        { id: "models", label: t("tabModels"), count: models.length || null },
        { id: "config", label: t("tabConfig") },
        { id: "test", label: t("tabQuickTest") }
      );
    }
    tabs.push({ id: "details", label: t("more") });
    if (!tabs.some((t) => t.id === state.detailTab)) {
      state.detailTab = "accounts";
    }
    const activeTab = state.detailTab;

    const tabsHtml = `<div class="detail-tabs" role="tablist">
      ${tabs
        .map(
          (t) => `<button type="button" role="tab" aria-selected="${activeTab === t.id ? "true" : "false"}" class="detail-tab ${activeTab === t.id ? "active" : ""}" data-tab="${t.id}">
            <span>${esc(t.label)}</span>
            ${t.count != null ? `<span class="detail-tab-count">${t.count}</span>` : ""}
          </button>`
        )
        .join("")}
    </div>`;

    const isRechecking = isPending(`recheck:${rt.id}`);
    let tabBodyHtml = "";
    if (activeTab === "accounts") {
      tabBodyHtml = `${renderProfilesSection(rt)}`;
    } else if (activeTab === "models" && isSignedIn) {
      tabBodyHtml = `<div class="section-card">
        <div class="section-header section-header-actions-only">
          <button id="load-models-btn" class="btn btn-secondary btn-sm btn-icon-sq" type="button" title="${esc(t("refresh"))}" aria-label="${esc(t("refresh"))}" ${!rt.installed || isLoadingModels ? "disabled" : ""}>
            ${refreshIconSvg(isLoadingModels)}
          </button>
        </div>
        ${modelsHtml}
      </div>`;
    } else if (activeTab === "config" && isSignedIn) {
      tabBodyHtml = `<div class="section-card">
        ${rt.isPlugin ? `<div class="section-header section-header-actions-only"><button id="remove-acp-btn" class="btn btn-danger btn-sm" type="button">Remove agent</button></div>` : ""}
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
            <button id="save-binary-btn" class="btn btn-secondary" type="button">Save</button>
            ${rt.configuredBinaryPath ? `<button id="clear-binary-btn" class="btn btn-secondary" type="button">Clear</button>` : ""}
          </div>
        </div>
      </div>`;
    } else if (activeTab === "test" && isSignedIn) {
      tabBodyHtml = `<div class="section-card">
        <div class="field-row field-row-test">
          <label class="field">
            <span>Model</span>
            <select id="test-model-select">${modelOptions}</select>
          </label>
          <label class="field">
            <span>Reasoning</span>
            <select id="test-reasoning-select">${reasoningOptions}</select>
          </label>
        </div>
        <div class="field">
          <label for="test-prompt-input" class="field-label">Prompt</label>
          <div class="prompt-action-row">
            <input id="test-prompt-input" value="Call get_host_status and summarize in one short sentence." />
            <button id="run-test-btn" class="btn btn-primary" type="button" ${!canToggle ? "disabled" : ""}>Run test</button>
            <button id="stop-test-btn" class="btn btn-secondary hidden" type="button">Stop</button>
          </div>
        </div>
        <div id="test-console" class="console-output hidden"></div>
        <div id="test-meta" class="console-meta hidden"></div>
      </div>`;
    } else if (activeTab === "details") {
      const loginCmd = rt.effectiveLoginCommand || rt.loginCommand || "";
      tabBodyHtml = `<div class="section-card">
        <div class="kv-grid">
          <div class="kv-label">${esc(t("status"))}</div>
          <div class="kv-value">${rt.installed ? `<span class="pill pill-success">${esc(t("installed"))}</span>` : `<span class="pill pill-danger">${esc(t("notInstalled"))}</span>`}</div>
          <div class="kv-label">${esc(t("version"))}</div>
          <div class="kv-value mono">${esc(rt.version || "—")}${rt.testedVersion ? ` <span class="row-subtitle">(tested: v${esc(rt.testedVersion)})</span>` : ""}</div>
          <div class="kv-label">${esc(t("binaryPath"))}</div>
          <div class="kv-value mono">${esc(rt.binaryPath || "Not found")}${rt.binarySource ? ` <span class="pill">${esc(rt.binarySource)}</span>` : ""}</div>
          ${loginCmd ? `<div class="kv-label">${esc(t("loginCommand"))}</div><div class="kv-value mono">${esc(loginCmd)}</div>` : ""}
        </div>
      </div>`;
    }

    detailView.innerHTML = `
      <div class="detail-topbar">
        <button id="back-btn" class="back-btn" type="button" aria-label="${esc(t("back"))}">
          <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <polyline points="15 18 9 12 15 6" />
          </svg>
          <span class="back-btn-label">${esc(t("pageTitle"))}</span>
        </button>

        <div class="detail-header">
          <div class="detail-title-group">
            <div class="brand-icon">${brandIcon(rt.id)}</div>
            <div class="detail-title-meta">
              <div class="row-title-line">
                <h1 class="detail-title">${esc(rt.name)}</h1>
                ${statusBadges(rt)}
              </div>
              <div class="row-subtitle mono detail-cli-sub">${esc(rt.cliCommand || rt.id)}</div>
            </div>
          </div>
          <div class="detail-actions">
            ${renderHealthPill(rt)}
            ${installActionHtml}
            <button id="detail-recheck-btn" class="btn btn-secondary btn-sm btn-icon-sq" type="button" title="${esc(t("recheck"))}" aria-label="${esc(t("recheck"))}" ${isRechecking ? "disabled" : ""}>${refreshIconSvg(isRechecking)}</button>
            ${
              rt.isPlugin && !isSignedIn
                ? `<button id="remove-acp-btn" class="btn btn-danger btn-sm" type="button">Remove</button>`
                : ""
            }
            ${
              state.allowToggle
                ? `<label class="switch">
              <input id="detail-toggle" type="checkbox" ${rt.enabled ? "checked" : ""} ${canToggle ? "" : "disabled"} />
              <span class="slider"></span>
            </label>`
                : ""
            }
          </div>
        </div>
      </div>

      ${tabsHtml}
      <div class="detail-tab-panel" role="tabpanel">
        ${diagsHtml}
        <div id="install-console" class="console-output hidden"></div>
        <div id="install-meta" class="console-meta hidden"></div>
        ${tabBodyHtml}
      </div>
    `;

    document.getElementById("back-btn").addEventListener("click", closeDetail);


    detailView.querySelectorAll("button.detail-tab[data-tab]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const next = btn.dataset.tab;
        if (!next || next === state.detailTab) return;
        if (state.detailTab === "test") stopActiveTest();
        if (state.detailTab === "accounts") {
          stopActiveLogin();
          state.loginProfileId = null;
          state.addAccountModal = null;
          syncAddAccountModal();
          cleanupPendingNewProfile();
        }
        state.openMenuProfileId = null;
        state.editingProfileId = null;
        state.detailTab = next;
        writeNavHash(rt.id, next);
        renderDetail();
        if (next === "accounts") {
          loadProfilesAndHistory(rt.id, true);
        } else if (next === "models" && isSignedIn && !state.modelsByRuntime.has(rt.id) && !state.loadingModels.has(rt.id)) {
          loadModels(rt.id, false);
        } else if (next === "test" && isSignedIn && !state.modelsByRuntime.has(rt.id) && !state.loadingModels.has(rt.id)) {
          loadModels(rt.id, false);
        }
      });
    });

    document.getElementById("detail-toggle")?.addEventListener("change", async (e) => {
      const input = e.currentTarget;
      const nextEnabled = Boolean(input.checked);
      input.disabled = true;
      try {
        await updateRuntime(rt.id, { enabled: nextEnabled });
        showToast(`${nextEnabled ? "Enabled" : "Disabled"} ${rt.name}`);
      } catch (err) {
        input.checked = !nextEnabled;
        showToast(err.message);
      } finally {
        renderDetail();
      }
    });

    document.getElementById("detail-recheck-btn")?.addEventListener("click", async () => {
      const key = `recheck:${rt.id}`;
      if (isPending(key)) return;
      setPending(key);
      renderDetail();
      try {
        await loadRuntimes(true);
        await loadProfilesAndHistory(rt.id, true);
        showToast("Rechecked runtimes & account usage");
      } catch (err) {
        showToast(err.message);
      } finally {
        clearPending(key);
        if (state.selectedId === rt.id) renderDetail();
      }
    });

    document.getElementById("perm-mode-select")?.addEventListener("change", async (e) => {
      const sel = e.currentTarget;
      const prevMode = rt.permissionMode;
      const nextMode = sel.value;
      sel.disabled = true;
      try {
        await updateRuntime(rt.id, { permissionMode: nextMode });
        showToast(`Permission mode updated to ${nextMode}`);
      } catch (err) {
        sel.value = prevMode;
        showToast(err.message);
      } finally {
        renderDetail();
      }
    });

    document.getElementById("save-binary-btn")?.addEventListener("click", async (e) => {
      const btn = e.currentTarget;
      const input = document.getElementById("binary-path-input");
      const clearBtn = document.getElementById("clear-binary-btn");
      const val = input.value.trim();
      const restore = setButtonPending(btn, state.lang === "vi" ? "Đang lưu…" : "Saving…");
      if (input) input.disabled = true;
      if (clearBtn) clearBtn.disabled = true;
      try {
        await updateRuntime(rt.id, { binaryPath: val });
        showToast("Binary path updated");
      } catch (err) {
        showToast(err.message);
      } finally {
        restore();
        if (input) input.disabled = false;
        if (clearBtn) clearBtn.disabled = false;
        renderDetail();
      }
    });

    document.getElementById("clear-binary-btn")?.addEventListener("click", async (e) => {
      const btn = e.currentTarget;
      const input = document.getElementById("binary-path-input");
      const saveBtn = document.getElementById("save-binary-btn");
      const restore = setButtonPending(btn, state.lang === "vi" ? "Đang xoá…" : "Clearing…");
      if (input) input.disabled = true;
      if (saveBtn) saveBtn.disabled = true;
      try {
        await updateRuntime(rt.id, { binaryPath: "" });
        showToast("Cleared custom binary path");
      } catch (err) {
        showToast(err.message);
      } finally {
        restore();
        if (input) input.disabled = false;
        if (saveBtn) saveBtn.disabled = false;
        renderDetail();
      }
    });

    document.getElementById("remove-acp-btn")?.addEventListener("click", async (e) => {
      const msg = state.lang === "vi" ? `Xoá runtime tuỳ chỉnh "${rt.name}"?` : `Remove custom runtime "${rt.name}"?`;
      if (!window.confirm(msg)) return;
      const restore = setButtonPending(e.currentTarget, state.lang === "vi" ? "Đang xoá…" : "Removing…");
      try {
        await apiJSON(`/api/runtimes/acp/${encodeURIComponent(rt.id)}`, { method: "DELETE" });
        await loadRuntimes(false);
        showToast(`Removed ${rt.name}`);
        closeDetail();
      } catch (err) {
        restore();
        showToast(err.message);
      }
    });

    document.getElementById("install-runtime-btn")?.addEventListener("click", () => {
      runInstallOrUpdate(rt.id, canInstall ? "install" : "update");
    });
    document.getElementById("overview-login-btn")?.addEventListener("click", () => {
      const profState = state.profilesByRuntime.get(rt.id);
      const targetProfileId = profState?.activeProfileId || rt.activeProfileId || "default";
      state.detailTab = "accounts";
      state.accountsSubTab = "list";
      state.openMenuProfileId = null;
      state.loginProfileId = targetProfileId;
      writeNavHash(rt.id, "accounts");
      renderDetail();
      runProfileLogin(rt.id, targetProfileId);
    });
    document.getElementById("load-models-btn")?.addEventListener("click", () => loadModels(rt.id, true));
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

    bindProfileEvents(rt);
    updateDock();
  }

  function renderProfilesSection(rt) {
    const profState = state.profilesByRuntime.get(rt.id);
    const activeId = profState?.activeProfileId || rt.activeProfileId || "default";
    const pendingId = state.pendingNewProfile?.runtimeId === rt.id ? state.pendingNewProfile.profileId : null;
    const profiles = (profState?.profiles || rt.profiles || []).filter((p) => p.id !== pendingId);
    const isSysActive = activeId === "default";
    const canLogin = rt.installed && Boolean(rt.loginCommand);

    // Title always shows the login email (account); the user-entered label is a separate optional chip.
    const renderProfileTitle = (profileId, currentLabel, badgesHtml, isActive = false, titleText = "") => {
      if (state.editingProfileId === profileId) {
        return `<form class="inline-rename-form" data-rename-form="${esc(profileId)}">
          <input class="rename-input" type="text" value="${esc(currentLabel)}" placeholder="Label (optional)" />
          <button type="submit" class="btn btn-primary btn-sm">Save</button>
          <button type="button" class="btn btn-secondary btn-sm" data-cancel-rename="1">Cancel</button>
        </form>`;
      }
      const title = titleText || currentLabel;
      const labelChip = currentLabel && currentLabel !== title
        ? `<span class="pill pill-label" title="Label">${esc(currentLabel)}</span>`
        : "";
      return `<div class="profile-title-line">
        ${isActive ? `<span class="active-dot" aria-hidden="true"></span>` : ""}
        <span class="profile-name">${esc(title)}</span>
        ${badgesHtml}${labelChip}
      </div>`;
    };

    const moreIconSvg = `<svg viewBox="0 0 16 16" width="15" height="15" aria-hidden="true" fill="currentColor">
      <circle cx="3" cy="8" r="1.35"/>
      <circle cx="8" cy="8" r="1.35"/>
      <circle cx="13" cy="8" r="1.35"/>
    </svg>`;

    const renderMoreMenu = (profileId, { isSignedIn, isSystem }) => {
      const isOpen = state.openMenuProfileId === profileId;
      const items = [];
      if (canLogin) {
        items.push(
          `<button type="button" class="account-menu-item" role="menuitem" data-login-profile="${esc(profileId)}">${
            isSignedIn ? esc(t("reSignIn")) : esc(t("signIn"))
          }</button>`
        );
      }
      if (isSignedIn) {
        items.push(
          `<button type="button" class="account-menu-item" role="menuitem" data-logout-profile="${esc(profileId)}">${esc(t("signedOut") === "Chưa đăng nhập" ? "Đăng xuất" : "Sign out")}</button>`
        );
      }
      items.push(
        `<button type="button" class="account-menu-item" role="menuitem" data-edit-profile="${esc(profileId)}">${esc(t("rename"))}</button>`
      );
      if (!isSystem) {
        items.push(`<div class="account-menu-sep" role="separator"></div>`);
        items.push(
          `<button type="button" class="account-menu-item account-menu-item-danger" role="menuitem" data-delete-profile="${esc(profileId)}">${esc(t("delete"))}</button>`
        );
      }
      return `<div class="account-menu-wrap">
        <button type="button" class="btn btn-secondary btn-sm btn-icon-more" data-toggle-menu="${esc(profileId)}" aria-label="More actions" aria-haspopup="menu" aria-expanded="${isOpen ? "true" : "false"}">${moreIconSvg}</button>
        ${isOpen ? `<div class="account-menu" role="menu">${items.join("")}</div>` : ""}
      </div>`;
    };

    const renderInlineLoginActions = () => `<div id="login-url-bar" class="login-url-bar hidden"></div>
      <button id="stop-login-btn" class="btn btn-secondary btn-sm btn-icon-close" type="button" title="${esc(t("cancel"))}" aria-label="${esc(t("cancel"))}">
        <svg width="12" height="12" viewBox="0 0 12 12" fill="none" aria-hidden="true">
          <path d="M2.5 2.5l7 7M9.5 2.5l-7 7" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
        </svg>
      </button>`;

    const renderInlineLoginPanel = () => `<div id="login-panel" class="login-panel login-panel-inline">
      <form id="login-input-form" class="login-input-inline hidden">
        <input id="login-code-input" class="rename-input mono" type="text" aria-label="Authorization code or callback URL" placeholder="${esc(t("pasteTokenPlaceholder"))}" autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false" writingsuggestions="false" />
        <button id="login-verify-btn" type="submit" class="btn btn-primary btn-sm">${esc(t("verify"))}</button>
      </form>
      <span id="login-meta" class="login-panel-status" role="status" aria-live="polite">${esc(t("loading"))}</span>
      <details id="login-log-details" class="login-log-details hidden">
        <summary>Show CLI output</summary>
        <div id="login-console" class="console-output"></div>
      </details>
    </div>`;

    const rows = [];
    if (profiles.length === 0 || isSysActive) {
      const sysSignedIn = rt.auth?.status === "signed-in";
      const sysLabel = profState?.systemLabel || (isSysActive && rt.activeProfileLabel) || "System Default";
      const sysUserLabel = profState?.systemLabel || "";
      const sysMeta = sysSignedIn
        ? [rt.auth?.billing && rt.auth.billing !== "unknown" ? rt.auth.billing : ""].filter(Boolean).join(" · ") || "Signed in"
        : "Not signed in";
      const sysLimits = (profState?.systemLimits && profState.systemLimits.length)
        ? profState.systemLimits
        : (isSysActive && rt.limits?.length ? rt.limits : []);
      const sysLimitsHtml = sysLimits.length ? `<div class="profile-limits">${renderLimits(sysLimits, { showReset: true, runtimeId: `${rt.id}:default` })}</div>` : "";
      const isEditingSys = state.editingProfileId === "default";
      const isMenuOpen = state.openMenuProfileId === "default";
      const isLoggingInSys = state.loginProfileId === "default";
      const sysBadges = `${!sysSignedIn && !isLoggingInSys ? `<span class="pill pill-warn">Signed out</span>` : ""}`;
      const sysPendingKey = `profile:${rt.id}:default`;
      const isSysPending = isPending(sysPendingKey);
      const sysPendingLabel = state.pendingLabels.get(sysPendingKey) || t("loading");
      rows.push(`<div class="profile-item ${isSysActive ? "active" : ""} ${isMenuOpen ? "menu-open" : ""} ${isLoggingInSys ? "login-open" : ""} ${isSysPending ? "is-pending" : ""}">
        <div class="profile-row-main">
          <div class="profile-info">
            ${renderProfileTitle("default", sysUserLabel, sysBadges, isSysActive, (sysSignedIn && rt.auth?.account) || sysLabel)}
            <div class="profile-meta">${esc(sysMeta)}</div>
          </div>
          ${
            !isEditingSys
              ? `<div class="profile-actions">
                  ${isSysPending ? `<span class="pending-pill">${spinnerHtml()}${esc(sysPendingLabel)}</span>` : ""}
                  ${!isSysPending && isLoggingInSys ? renderInlineLoginActions() : ""}
                  ${!isSysPending && !isLoggingInSys && isSysActive ? `<span class="btn btn-sm btn-active-state">Active</span>` : ""}
                  ${!isSysPending && !sysSignedIn && canLogin && !isLoggingInSys ? `<button type="button" class="btn btn-primary btn-sm" data-login-profile="default">Sign in</button>` : ""}
                  ${!isSysPending && !isLoggingInSys ? renderMoreMenu("default", { isSignedIn: sysSignedIn, isSystem: true }) : ""}
                </div>`
              : ""
          }
        </div>
        ${sysLimitsHtml}
        ${isLoggingInSys ? renderInlineLoginPanel() : ""}
      </div>`);
    }

    const autoSwitch = Boolean(profState?.autoSwitch);
    const smartSort = Boolean(profState?.smartSort);
    const isReordering = isPending(`reorder:${rt.id}`);
    for (let pIdx = 0; pIdx < profiles.length; pIdx++) {
      const p = profiles[pIdx];
      const isActive = activeId === p.id;
      const isSignedIn = p.authStatus === "signed-in" || p.hasSnapshot;
      const isEditing = state.editingProfileId === p.id;
      const isMenuOpen = state.openMenuProfileId === p.id;
      const isLoggingIn = state.loginProfileId === p.id;
      const authPill =
        !isSignedIn && !isLoggingIn
          ? `<span class="pill pill-warn">Signed out</span>`
          : "";
      const metaParts = [];
      if (p.billing && p.billing !== "unknown") {
        metaParts.push(p.billing === "subscription" ? "Sub" : p.billing);
      }
      if (p.lastUsedAt) metaParts.push(formatCompactTime(p.lastUsedAt));
      const profLimits = (p.limits && p.limits.length) ? p.limits : (isActive && rt.limits?.length ? rt.limits : []);
      const limitsHtml = profLimits.length ? `<div class="profile-limits">${renderLimits(profLimits, { showReset: true, runtimeId: `${rt.id}:${p.id}` })}</div>` : "";
      const profPendingKey = `profile:${rt.id}:${p.id}`;
      const isProfPending = isPending(profPendingKey);
      const profPendingLabel = state.pendingLabels.get(profPendingKey) || t("loading");
      const priorityPill = autoSwitch && !(isLoggingIn && !isSignedIn) ? `<span class="pill pill-priority">#${pIdx + 1}</span>` : "";
      const profBadges = `${priorityPill}${authPill}`;
      const canDrag = !smartSort && !isReordering && !isProfPending && profiles.length > 1 && !isEditing && !isLoggingIn;
      const dragHandleBtn = canDrag
        ? `<button type="button" class="btn btn-secondary btn-sm btn-icon-drag" data-drag-handle="${esc(p.id)}" title="Drag to reorder (or press ↑ / ↓)" aria-label="Drag to reorder">
            <svg width="12" height="12" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
              <circle cx="5.5" cy="3.5" r="1.2"/><circle cx="10.5" cy="3.5" r="1.2"/>
              <circle cx="5.5" cy="8" r="1.2"/><circle cx="10.5" cy="8" r="1.2"/>
              <circle cx="5.5" cy="12.5" r="1.2"/><circle cx="10.5" cy="12.5" r="1.2"/>
            </svg>
          </button>`
        : "";

      const displayTitle = p.account || p.label || (isLoggingIn ? (state.lang === "vi" ? "Đang đăng nhập…" : "Signing in…") : (state.lang === "vi" ? "Tài khoản mới" : "New account"));
      const itemHtml = `<div class="profile-item ${isActive ? "active" : ""} ${isMenuOpen ? "menu-open" : ""} ${isLoggingIn ? "login-open" : ""} ${isProfPending ? "is-pending" : ""}" data-profile-id="${esc(p.id)}" ${canDrag ? `draggable="true"` : ""}>
        <div class="profile-row-main">
          <div class="profile-info">
            ${renderProfileTitle(p.id, p.label || "", `${priorityPill}${authPill}`, isActive, displayTitle)}
            ${metaParts.length ? `<div class="profile-meta">${esc(metaParts.join(" · "))}</div>` : ""}
          </div>
          ${
            !isEditing
              ? `<div class="profile-actions">
                  ${isProfPending ? `<span class="pending-pill">${spinnerHtml()}${esc(profPendingLabel)}</span>` : ""}
                  ${!isProfPending && isLoggingIn ? renderInlineLoginActions() : ""}
                  ${!isProfPending && !isLoggingIn ? dragHandleBtn : ""}
                  ${!isProfPending && !isLoggingIn && isActive ? `<span class="btn btn-sm btn-active-state">${esc(t("active"))}</span>` : ""}
                  ${!isProfPending && !isLoggingIn && !isActive && isSignedIn ? `<button type="button" class="btn btn-secondary btn-sm btn-use-accent" data-switch-profile="${esc(p.id)}">${esc(t("use"))}</button>` : ""}
                  ${!isProfPending && !isSignedIn && canLogin && !isLoggingIn ? `<button type="button" class="btn btn-primary btn-sm" data-login-profile="${esc(p.id)}">${esc(t("signIn"))}</button>` : ""}
                  ${!isProfPending && !isLoggingIn ? renderMoreMenu(p.id, { isSignedIn, isSystem: false }) : ""}
                </div>`
              : ""
          }
        </div>
        ${limitsHtml}
        ${isLoggingIn ? renderInlineLoginPanel() : ""}
      </div>`;
      if (isLoggingIn && !isSignedIn) {
        rows.unshift(itemHtml);
      } else {
        rows.push(itemHtml);
      }
    }

    const addFormHtml = state.showAddProfile
      ? `<form id="add-profile-form" class="profile-add-form">
          <label class="field">
            <span>${esc(t("accountLabel"))}</span>
            <input id="new-profile-label" required placeholder="e.g. Work, Personal" />
          </label>
          <label class="checkbox-field" style="margin-bottom:10px;">
            <input id="new-profile-activate" type="checkbox" checked />
            <span>${esc(t("switchImmediate"))}</span>
          </label>
          <div style="display:flex; gap:8px; justify-content:flex-end;">
            <button id="cancel-add-profile-btn" type="button" class="btn btn-secondary btn-sm">${esc(t("cancel"))}</button>
            <button type="submit" class="btn btn-primary btn-sm">${esc(t("add"))}</button>
          </div>
        </form>`
      : "";

    const supportsVault = Boolean(profState?.supportsVault ?? rt.supportsVault);
    const historyEntries = state.historyByRuntime.get(rt.id) || [];
    const subTab = state.accountsSubTab === "history" ? "history" : "list";

    const totalAccountsCount = profiles.length + (profiles.length === 0 || isSysActive ? 1 : 0);
    const mobileHeaderLabel = subTab === "list"
      ? (state.lang === "vi" ? `${totalAccountsCount} tài khoản` : `${totalAccountsCount} accounts`)
      : `${t("history")}${historyEntries.length ? ` (${historyEntries.length})` : ""}`;

    const subTabsHtml = `<div class="sub-tabs" role="tablist">
      <button type="button" role="tab" aria-selected="${subTab === "list" ? "true" : "false"}" class="sub-tab ${subTab === "list" ? "active" : ""}" data-accounts-subtab="list">${esc(t("listAccount"))}</button>
      <button type="button" role="tab" aria-selected="${subTab === "history" ? "true" : "false"}" class="sub-tab ${subTab === "history" ? "active" : ""}" data-accounts-subtab="history">${esc(t("history"))}${historyEntries.length ? ` <span class="sub-tab-count">${historyEntries.length}</span>` : ""}</button>
    </div>
    <span class="accounts-mobile-title">${esc(mobileHeaderLabel)}</span>`;

    const isRefreshingProf = state.refreshingProfiles.has(rt.id);
    const isSavingSmartSort = isPending(`smartSort:${rt.id}`);
    const isSavingAutoSwitch = isPending(`autoSwitch:${rt.id}`);
    const hasActiveAccountPref = smartSort || autoSwitch;
    const headerActionsHtml = subTab === "list"
      ? `<div class="accounts-toolbar-actions">
          <div class="accounts-primary-actions">
            ${isRefreshingProf ? `<span class="accounts-refresh-spinner" role="status" aria-label="${esc(t("refreshing"))}" title="${esc(t("refreshing"))}">${spinnerHtml()}</span>` : ""}
            ${supportsVault && isSysActive && rt.auth?.status === "signed-in" ? `<button id="capture-profile-btn" class="btn btn-primary btn-sm" type="button">${esc(t("saveCurrent"))}</button>` : ""}
            <button id="mobile-toggle-history-btn" class="btn btn-secondary btn-sm btn-icon-sq mobile-only-btn" type="button" title="${esc(t("history"))}" aria-label="${esc(t("history"))}">${clockIconSvg()}</button>
            ${profiles.length > 1 ? `<button id="mobile-accounts-prefs-btn" class="btn btn-secondary btn-sm btn-icon-sq mobile-only-btn ${hasActiveAccountPref ? "is-active-icon" : ""}" type="button" title="${esc(state.lang === "vi" ? "Tuỳ chọn tài khoản" : "Account options")}" aria-label="${esc(state.lang === "vi" ? "Tuỳ chọn tài khoản" : "Account options")}">${slidersIconSvg()}</button>` : ""}
            <button id="toggle-add-profile-btn" class="btn btn-secondary btn-sm btn-icon-add" type="button" title="${esc(t("addAccount"))}" aria-label="${esc(t("addAccount"))}">
              <svg width="12" height="12" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                <path d="M6 2v8M2 6h8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/>
              </svg>
            </button>
          </div>
          ${profiles.length > 1 ? `<div class="accounts-toggles-group">
            <label class="auto-switch-toggle" title="Automatically sort by earliest quota reset; turn off to reorder manually">
              <span class="auto-switch-label">${isSavingSmartSort ? spinnerHtml() : ""}${esc(t("smartSort"))}</span>
              <span class="switch switch-sm">
                <input id="toggle-smart-sort-input" type="checkbox" ${smartSort ? "checked" : ""} ${isSavingSmartSort ? "disabled" : ""} />
                <span class="slider"></span>
              </span>
            </label>
            <label class="auto-switch-toggle" title="Auto-switch in priority order when 5h or 7d quota reaches 100%">
              <span class="auto-switch-label">${isSavingAutoSwitch ? spinnerHtml() : ""}${esc(t("autoSwitch"))}</span>
              <span class="switch switch-sm">
                <input id="toggle-auto-switch-input" type="checkbox" ${autoSwitch ? "checked" : ""} ${isSavingAutoSwitch ? "disabled" : ""} />
                <span class="slider"></span>
              </span>
            </label>
          </div>` : ""}
        </div>`
      : `<div class="accounts-toolbar-actions">
          <div class="accounts-primary-actions">
            <button id="mobile-toggle-history-btn" class="btn btn-secondary btn-sm btn-icon-sq mobile-only-btn" type="button" title="${esc(t("listAccount"))}" aria-label="${esc(t("listAccount"))}">${listIconSvg()}</button>
            ${historyEntries.length ? `<button id="clear-history-btn" class="btn btn-secondary btn-sm btn-icon-sq" type="button" title="${esc(t("clear"))}" aria-label="${esc(t("clear"))}">${trashIconSvg()}</button>` : ""}
          </div>
        </div>`;

    const bodyHtml = subTab === "list"
      ? `<div class="profile-list">${rows.join("")}</div>${addFormHtml}`
      : historyEntries.length
        ? `<div class="history-list">
            ${historyEntries
              .map(
                (h) => `<div class="history-item">
                  <div class="history-main">
                    ${eventBadge(h.event)}
                    <span>${esc(h.profileName || h.profileId || "System Default")}</span>
                    ${h.account && h.account !== h.profileName ? `<span class="row-subtitle">· ${esc(h.account)}</span>` : ""}
                  </div>
                  <span class="history-time">${esc(formatTime(h.timestamp))}</span>
                </div>`
              )
              .join("")}
          </div>`
        : `<div class="row-subtitle">${esc(t("noHistory"))}</div>`;

    return `<div class="section-card">
      <div class="section-header accounts-section-header">
        ${subTabsHtml}
        ${headerActionsHtml}
      </div>
      ${bodyHtml}
    </div>`;
  }

  function renderAddAccountModalMarkup(rt) {
    const isVi = state.lang === "vi";
    return `<div id="add-account-modal" class="modal-backdrop" role="dialog" aria-modal="true" aria-labelledby="add-account-modal-title">
      <div class="modal-card add-account-modal-card">
        <div class="modal-header add-account-modal-header">
          <div class="add-account-title-wrap">
            <div class="brand-icon add-account-brand">${brandIcon(rt.id)}</div>
            <div>
              <h2 id="add-account-modal-title">${esc(t("addAccount"))}</h2>
              <div class="add-account-subtitle">${esc(rt.name)}</div>
            </div>
          </div>
          <button id="stop-login-btn" class="btn btn-secondary btn-sm btn-icon-close" type="button" title="${esc(t("cancel"))}" aria-label="${esc(t("cancel"))}">
            <svg width="12" height="12" viewBox="0 0 12 12" fill="none" aria-hidden="true">
              <path d="M2.5 2.5l7 7M9.5 2.5l-7 7" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
            </svg>
          </button>
        </div>
        <div id="login-panel" class="add-account-body">
          <div class="add-step-row">
            <div class="add-step-info">
              <span class="add-step-num">1</span>
              <div class="add-step-text">
                <div class="add-step-title">${esc(isVi ? "Đăng nhập trên trình duyệt" : "Sign in in your browser")}</div>
                <span id="login-meta" class="login-panel-status" role="status" aria-live="polite">${esc(isVi ? "Mở trình duyệt sau 2 giây…" : "Opening browser in 2s…")}</span>
              </div>
            </div>
            <div id="login-url-bar" class="login-url-bar hidden"></div>
          </div>
          <div id="login-step-verify" class="add-step-block hidden">
            <div class="add-step-label-row">
              <span class="add-step-num">2</span>
              <label for="login-code-input" class="add-step-title">${esc(isVi ? "Hoàn tất xác thực" : "Complete verification")}</label>
            </div>
            <form id="login-input-form" class="login-input-inline">
              <input id="login-code-input" class="rename-input mono" type="text" aria-label="Authorization code or callback URL" placeholder="${esc(t("pasteTokenPlaceholder"))}" autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false" writingsuggestions="false" />
              <button id="login-verify-btn" type="submit" class="btn btn-primary">${esc(t("verify"))}</button>
            </form>
          </div>
          <details id="login-log-details" class="login-log-details hidden">
            <summary>Show CLI output</summary>
            <div id="login-console" class="console-output"></div>
          </details>
        </div>
      </div>
    </div>`;
  }

  function syncAddAccountModal() {
    const host = document.getElementById("add-account-modal-host");
    if (!host) return;
    const modal = state.addAccountModal;
    const rt = modal ? findRuntime(modal.runtimeId) : null;
    const nextKey = modal && rt ? `${modal.runtimeId}:${modal.profileId}` : "";
    if (host.dataset.modalKey === nextKey) return;
    if (!nextKey) {
      host.innerHTML = "";
      host.dataset.modalKey = "";
      syncModalScrollLock();
      return;
    }
    host.innerHTML = renderAddAccountModalMarkup(rt);
    host.dataset.modalKey = nextKey;
    bindLoginUIEvents();
    syncModalScrollLock();
  }

  function renderHistorySection(rt) {
    const entries = state.historyByRuntime.get(rt.id) || [];
    if (!entries.length) return "";
    return `<details class="section-card history-details">
      <summary class="history-summary">
        <span class="section-title">Login History (${entries.length})</span>
        <span class="history-summary-hint">Show</span>
      </summary>
      <div class="history-body">
        <div class="history-list">
          ${entries
            .map(
              (h) => `<div class="history-item">
                <div class="history-main">
                  ${eventBadge(h.event)}
                  <span>${esc(h.profileName || h.profileId || "System Default")}</span>
                  ${h.account && h.account !== h.profileName ? `<span class="row-subtitle">· ${esc(h.account)}</span>` : ""}
                </div>
                <span class="history-time">${esc(formatTime(h.timestamp))}</span>
              </div>`
            )
            .join("")}
        </div>
        <div style="display:flex; justify-content:flex-end; margin-top:8px;">
          <button id="clear-history-btn" class="btn btn-secondary btn-sm" type="button">Clear history</button>
        </div>
      </div>
    </details>`;
  }

  function bindProfileEvents(rt) {
    detailView.querySelectorAll("button[data-accounts-subtab]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const next = btn.dataset.accountsSubtab;
        if (!next || next === state.accountsSubTab) return;
        state.accountsSubTab = next;
        renderDetail();
      });
    });

    document.getElementById("mobile-toggle-history-btn")?.addEventListener("click", () => {
      state.accountsSubTab = state.accountsSubTab === "history" ? "list" : "history";
      renderDetail();
    });

    document.getElementById("mobile-accounts-prefs-btn")?.addEventListener("click", () => {
      openAccountsPrefsModal(rt);
    });
    document.getElementById("capture-profile-btn")?.addEventListener("click", async (e) => {
      const btn = e.currentTarget;
      const restore = setButtonPending(btn, state.lang === "vi" ? "Đang lưu…" : "Saving…");
      try {
        const data = await apiJSON(`/api/runtimes/${encodeURIComponent(rt.id)}/profiles/capture`, {
          method: "POST",
          body: JSON.stringify({ activate: true }),
        });
        if (data.runtime) {
          const idx = state.runtimes.findIndex((r) => r.id === rt.id);
          if (idx >= 0) state.runtimes[idx] = data.runtime;
        }
        await loadProfilesAndHistory(rt.id);
        showToast(
          data.created
            ? `Saved "${data.profile?.label || "account"}" to vault`
            : `Updated saved credentials for "${data.profile?.label || "account"}"`
        );
      } catch (err) {
        restore();
        showToast(err.message);
      }
    });

    document.getElementById("toggle-add-profile-btn")?.addEventListener("click", async () => {
      const canLogin = rt.installed && Boolean(rt.loginCommand);
      if (!canLogin) {
        state.showAddProfile = !state.showAddProfile;
        renderDetail();
        if (state.showAddProfile) {
          document.getElementById("new-profile-label")?.focus();
        }
        return;
      }
      const key = `addProfile:${rt.id}`;
      if (isPending(key)) return;
      if (state.addAccountModal?.runtimeId === rt.id || state.activeLoginDelayTimer || state.activeLoginAbort) {
        return;
      }
      setPending(key);
      try {
        await cleanupPendingNewProfile();
        const data = await apiJSON(`/api/runtimes/${encodeURIComponent(rt.id)}/profiles`, {
          method: "POST",
          body: JSON.stringify({ label: "", activate: false }),
        });
        const created = data.profile;
        state.showAddProfile = false;
        state.openMenuProfileId = null;
        state.editingProfileId = null;
        state.loginProfileId = null;
        state.modelsByRuntime.delete(rt.id);
        if (created?.id) {
          state.pendingNewProfile = { runtimeId: rt.id, profileId: created.id };
          state.addAccountModal = { runtimeId: rt.id, profileId: created.id };
          syncAddAccountModal();
          renderDetail();
          runProfileLogin(rt.id, created.id, { delayMs: 2000 });
        } else {
          await loadProfilesAndHistory(rt.id);
        }
      } catch (err) {
        showToast(err.message);
      } finally {
        clearPending(key);
      }
    });

    document.getElementById("cancel-add-profile-btn")?.addEventListener("click", () => {
      state.showAddProfile = false;
      renderDetail();
    });

    document.getElementById("add-profile-form")?.addEventListener("submit", async (e) => {
      e.preventDefault();
      const form = e.currentTarget;
      const labelInput = document.getElementById("new-profile-label");
      const activateInput = document.getElementById("new-profile-activate");
      const cancelBtn = document.getElementById("cancel-add-profile-btn");
      const submitBtn = form.querySelector('button[type="submit"]');
      const label = labelInput?.value.trim() || "";
      const envRaw = document.getElementById("new-profile-env")?.value || "";
      const activate = Boolean(activateInput?.checked);
      const env = {};
      for (const line of envRaw.split("\n")) {
        const trimmed = line.trim();
        if (!trimmed || trimmed.startsWith("#")) continue;
        const eq = trimmed.indexOf("=");
        if (eq > 0) {
          env[trimmed.slice(0, eq).trim()] = trimmed.slice(eq + 1).trim();
        }
      }
      const restore = setButtonPending(submitBtn, state.lang === "vi" ? "Đang thêm…" : "Adding…");
      if (labelInput) labelInput.disabled = true;
      if (activateInput) activateInput.disabled = true;
      if (cancelBtn) cancelBtn.disabled = true;
      try {
        const data = await apiJSON(`/api/runtimes/${encodeURIComponent(rt.id)}/profiles`, {
          method: "POST",
          body: JSON.stringify({
            label,
            env: Object.keys(env).length ? env : undefined,
            activate,
          }),
        });
        state.showAddProfile = false;
        if (data.runtime) {
          const idx = state.runtimes.findIndex((r) => r.id === rt.id);
          if (idx >= 0) state.runtimes[idx] = data.runtime;
        }
        state.modelsByRuntime.delete(rt.id);
        await loadProfilesAndHistory(rt.id);
        showToast(`Created profile "${label}"`);
      } catch (err) {
        restore();
        if (labelInput) labelInput.disabled = false;
        if (activateInput) activateInput.disabled = false;
        if (cancelBtn) cancelBtn.disabled = false;
        showToast(err.message);
      }
    });

    document.getElementById("toggle-smart-sort-input")?.addEventListener("change", async (e) => {
      const key = `smartSort:${rt.id}`;
      if (isPending(key)) return;
      const input = e.currentTarget;
      const profState = state.profilesByRuntime.get(rt.id) || {};
      const nextEnabled = Boolean(input.checked);
      setPending(key);
      renderDetail();
      try {
        const data = await apiJSON(`/api/runtimes/${encodeURIComponent(rt.id)}/profiles/smart-sort`, {
          method: "PUT",
          body: JSON.stringify({ enabled: nextEnabled }),
        });
        state.profilesByRuntime.set(rt.id, {
          ...profState,
          smartSort: Boolean(data.smartSort),
          activeProfileId: data.activeProfileId || profState.activeProfileId,
          profiles: data.profiles || profState.profiles,
        });
        if (data.runtimeView) {
          const idx = state.runtimes.findIndex((r) => r.id === rt.id);
          if (idx >= 0) state.runtimes[idx] = data.runtimeView;
        }
        if (data.switchedTo) {
          showToast(`Auto-switched to ${data.switchedTo.account || data.switchedTo.label}`);
        } else {
          showToast(nextEnabled ? "Smart sort enabled" : "Manual sort unlocked");
        }
      } catch (err) {
        showToast(err.message);
      } finally {
        clearPending(key);
        if (state.selectedId === rt.id) renderDetail();
      }
    });

    document.getElementById("toggle-auto-switch-input")?.addEventListener("change", async (e) => {
      const key = `autoSwitch:${rt.id}`;
      if (isPending(key)) return;
      const input = e.currentTarget;
      const profState = state.profilesByRuntime.get(rt.id) || {};
      const nextEnabled = Boolean(input.checked);
      setPending(key);
      renderDetail();
      try {
        const data = await apiJSON(`/api/runtimes/${encodeURIComponent(rt.id)}/profiles/auto-switch`, {
          method: "PUT",
          body: JSON.stringify({ enabled: nextEnabled }),
        });
        state.profilesByRuntime.set(rt.id, {
          ...profState,
          autoSwitch: Boolean(data.autoSwitch),
          activeProfileId: data.activeProfileId || profState.activeProfileId,
          profiles: data.profiles || profState.profiles,
        });
        if (data.runtimeView) {
          const idx = state.runtimes.findIndex((r) => r.id === rt.id);
          if (idx >= 0) state.runtimes[idx] = data.runtimeView;
        }
        if (data.switchedTo) {
          showToast(`Auto-switched to ${data.switchedTo.account || data.switchedTo.label}`);
        } else {
          showToast(nextEnabled ? "Auto switch enabled" : "Auto switch disabled");
        }
      } catch (err) {
        showToast(err.message);
      } finally {
        clearPending(key);
        if (state.selectedId === rt.id) renderDetail();
      }
    });

    async function saveProfileOrder(newOrder) {
      const key = `reorder:${rt.id}`;
      if (isPending(key)) return;
      const profState = state.profilesByRuntime.get(rt.id) || {};
      const prevProfiles = Array.isArray(profState.profiles) ? [...profState.profiles] : [];
      const byId = new Map(prevProfiles.map((p) => [p.id, p]));
      const optimistic = newOrder.map((id) => byId.get(id)).filter(Boolean);
      for (const p of prevProfiles) {
        if (!newOrder.includes(p.id)) optimistic.push(p);
      }
      setPending(key);
      state.profilesByRuntime.set(rt.id, { ...profState, profiles: optimistic });
      renderDetail();
      try {
        const data = await apiJSON(`/api/runtimes/${encodeURIComponent(rt.id)}/profiles/order`, {
          method: "PUT",
          body: JSON.stringify({ order: newOrder }),
        });
        state.profilesByRuntime.set(rt.id, {
          ...profState,
          profiles: data.profiles || optimistic,
        });
      } catch (err) {
        state.profilesByRuntime.set(rt.id, { ...profState, profiles: prevProfiles });
        showToast(err.message);
      } finally {
        clearPending(key);
        if (state.selectedId === rt.id) renderDetail();
      }
    }

    function moveProfileInOrder(profileId, delta) {
      const profState = state.profilesByRuntime.get(rt.id) || {};
      const list = (profState.profiles || []).map((p) => p.id);
      const idx = list.indexOf(profileId);
      const targetIdx = idx + delta;
      if (idx < 0 || targetIdx < 0 || targetIdx >= list.length) return;
      [list[idx], list[targetIdx]] = [list[targetIdx], list[idx]];
      saveProfileOrder(list);
    }

    detailView.querySelectorAll("button[data-drag-handle]").forEach((btn) => {
      btn.addEventListener("keydown", (e) => {
        if (e.key === "ArrowUp") {
          e.preventDefault();
          moveProfileInOrder(btn.dataset.dragHandle, -1);
        } else if (e.key === "ArrowDown") {
          e.preventDefault();
          moveProfileInOrder(btn.dataset.dragHandle, 1);
        }
      });
    });

    let draggedProfileId = null;
    detailView.querySelectorAll("[data-profile-id][draggable='true']").forEach((item) => {
      item.addEventListener("dragstart", (e) => {
        draggedProfileId = item.dataset.profileId || null;
        item.classList.add("dragging");
        if (e.dataTransfer) e.dataTransfer.effectAllowed = "move";
      });
      item.addEventListener("dragover", (e) => {
        if (!draggedProfileId || draggedProfileId === item.dataset.profileId) return;
        e.preventDefault();
        item.classList.add("drag-over");
      });
      item.addEventListener("dragleave", () => {
        item.classList.remove("drag-over");
      });
      item.addEventListener("drop", (e) => {
        e.preventDefault();
        item.classList.remove("drag-over");
        const targetId = item.dataset.profileId;
        if (!draggedProfileId || !targetId || draggedProfileId === targetId) return;
        const profState = state.profilesByRuntime.get(rt.id) || {};
        const list = (profState.profiles || []).map((p) => p.id);
        const fromIdx = list.indexOf(draggedProfileId);
        const toIdx = list.indexOf(targetId);
        if (fromIdx < 0 || toIdx < 0) return;
        const [moved] = list.splice(fromIdx, 1);
        list.splice(toIdx, 0, moved);
        draggedProfileId = null;
        saveProfileOrder(list);
      });
      item.addEventListener("dragend", () => {
        draggedProfileId = null;
        detailView.querySelectorAll("[data-profile-id]").forEach((el) => {
          el.classList.remove("dragging", "drag-over");
        });
      });
    });

    detailView.querySelectorAll("button[data-toggle-menu]").forEach((btn) => {
      btn.addEventListener("click", (e) => {
        e.stopPropagation();
        const profileId = btn.dataset.toggleMenu;
        state.openMenuProfileId = state.openMenuProfileId === profileId ? null : profileId;
        renderDetail();
        if (state.openMenuProfileId) {
          const menuEl = detailView.querySelector(".profile-item.menu-open .account-menu");
          if (menuEl) {
            const rect = menuEl.getBoundingClientRect();
            if (rect.bottom > window.innerHeight - 12) {
              menuEl.classList.add("flip-up");
            }
          }
        }
      });
    });

    detailView.querySelectorAll("button[data-edit-profile]").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.openMenuProfileId = null;
        state.editingProfileId = btn.dataset.editProfile;
        renderDetail();
        const input = detailView.querySelector(".rename-input");
        if (input) {
          input.focus();
          input.select();
        }
      });
    });

    detailView.querySelectorAll("button[data-cancel-rename]").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.editingProfileId = null;
        renderDetail();
      });
    });

    detailView.querySelectorAll("form[data-rename-form]").forEach((form) => {
      form.addEventListener("keydown", (e) => {
        if (e.key === "Escape") {
          state.editingProfileId = null;
          renderDetail();
        }
      });
      form.addEventListener("submit", async (e) => {
        e.preventDefault();
        const profileId = form.dataset.renameForm;
        const input = form.querySelector(".rename-input");
        const submitBtn = form.querySelector('button[type="submit"]');
        const cancelBtn = form.querySelector("button[data-cancel-rename]");
        const label = input?.value.trim() || "";
        const restore = setButtonPending(submitBtn, state.lang === "vi" ? "Đang lưu…" : "Saving…");
        if (input) input.disabled = true;
        if (cancelBtn) cancelBtn.disabled = true;
        try {
          const data = await apiJSON(
            `/api/runtimes/${encodeURIComponent(rt.id)}/profiles/${encodeURIComponent(profileId)}`,
            {
              method: "PATCH",
              body: JSON.stringify({ label }),
            }
          );
          state.editingProfileId = null;
          if (data.runtime) {
            const idx = state.runtimes.findIndex((r) => r.id === rt.id);
            if (idx >= 0) state.runtimes[idx] = data.runtime;
          }
          await loadProfilesAndHistory(rt.id);
          showToast(label ? `Label set to "${label}"` : "Cleared label");
        } catch (err) {
          restore();
          if (input) input.disabled = false;
          if (cancelBtn) cancelBtn.disabled = false;
          showToast(err.message);
        }
      });
    });

    detailView.querySelectorAll("button[data-switch-profile]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const profileId = btn.dataset.switchProfile;
        const key = `profile:${rt.id}:${profileId}`;
        if (isPending(key)) return;
        setPending(key, state.lang === "vi" ? "Đang chuyển…" : "Switching…");
        renderDetail();
        try {
          const data = await apiJSON(
            `/api/runtimes/${encodeURIComponent(rt.id)}/profiles/${encodeURIComponent(profileId)}/switch`,
            { method: "POST" }
          );
          if (data.runtime) {
            const idx = state.runtimes.findIndex((r) => r.id === rt.id);
            if (idx >= 0) state.runtimes[idx] = data.runtime;
          }
          state.modelsByRuntime.delete(rt.id);
          await loadProfilesAndHistory(rt.id);
          showToast(`Switched ${rt.name} profile`);
        } catch (err) {
          showToast(err.message);
        } finally {
          clearPending(key);
          if (state.selectedId === rt.id) renderDetail();
        }
      });
    });

    detailView.querySelectorAll("button[data-delete-profile]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const profileId = btn.dataset.deleteProfile;
        const key = `profile:${rt.id}:${profileId}`;
        if (isPending(key)) return;
        state.openMenuProfileId = null;
        renderDetail();
        const confirmMsg = state.lang === "vi" ? "Xoá tài khoản này khỏi vault?" : "Delete this account profile from vault?";
        if (!window.confirm(confirmMsg)) return;
        setPending(key, state.lang === "vi" ? "Đang xoá…" : "Deleting…");
        renderDetail();
        try {
          const data = await apiJSON(
            `/api/runtimes/${encodeURIComponent(rt.id)}/profiles/${encodeURIComponent(profileId)}`,
            { method: "DELETE" }
          );
          if (data.runtime) {
            const idx = state.runtimes.findIndex((r) => r.id === rt.id);
            if (idx >= 0) state.runtimes[idx] = data.runtime;
          }
          state.modelsByRuntime.delete(rt.id);
          await loadProfilesAndHistory(rt.id);
          showToast("Deleted profile");
        } catch (err) {
          showToast(err.message);
        } finally {
          clearPending(key);
          if (state.selectedId === rt.id) renderDetail();
        }
      });
    });

    detailView.querySelectorAll("button[data-login-profile]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const profileId = btn.dataset.loginProfile;
        state.openMenuProfileId = null;
        state.loginProfileId = profileId;
        renderDetail();
        runProfileLogin(rt.id, profileId);
      });
    });

    detailView.querySelectorAll("button[data-logout-profile]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const profileId = btn.dataset.logoutProfile;
        const key = `profile:${rt.id}:${profileId}`;
        if (isPending(key)) return;
        state.openMenuProfileId = null;
        setPending(key, state.lang === "vi" ? "Đang đăng xuất…" : "Signing out…");
        renderDetail();
        try {
          const data = await apiJSON(
            `/api/runtimes/${encodeURIComponent(rt.id)}/profiles/${encodeURIComponent(profileId)}/logout`,
            { method: "POST" }
          );
          if (data.runtime) {
            const idx = state.runtimes.findIndex((r) => r.id === rt.id);
            if (idx >= 0) state.runtimes[idx] = data.runtime;
          }
          state.modelsByRuntime.delete(rt.id);
          await loadProfilesAndHistory(rt.id);
          showToast("Signed out (cleared app & vault credentials)");
        } catch (err) {
          showToast(err.message);
        } finally {
          clearPending(key);
          if (state.selectedId === rt.id) renderDetail();
        }
      });
    });

    detailView.querySelectorAll("button[data-copy-cmd]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const cmd = btn.dataset.copyCmd || "";
        try {
          await navigator.clipboard.writeText(cmd);
          showToast("Copied login command");
        } catch {
          showToast(cmd);
        }
      });
    });

    if (!state.addAccountModal) {
      bindLoginUIEvents();
    }

    document.getElementById("clear-history-btn")?.addEventListener("click", async (e) => {
      const btn = e.currentTarget;
      const restore = setButtonPending(btn, "");
      try {
        await apiJSON(`/api/login-history?runtime=${encodeURIComponent(rt.id)}`, {
          method: "DELETE",
        });
        state.historyByRuntime.set(rt.id, []);
        renderDetail();
        showToast("Cleared login history");
      } catch (err) {
        restore();
        showToast(err.message);
      }
    });
  }

  function bindLoginUIEvents() {
    let rawLoginToken = "";
    let autoVerifyTimer = null;

    function maskTokenPreview(token) {
      const s = String(token || "").trim();
      if (!s) return "";
      const visibleLen = Math.min(8, Math.max(3, Math.floor(s.length / 4)));
      if (s.length <= visibleLen) return s;
      return s.slice(0, visibleLen) + "••••••••";
    }

    const codeInputEl = document.getElementById("login-code-input");
    const loginInputFormEl = document.getElementById("login-input-form");

    function applyLoginToken(token, { delayMs = 1000, fromClipboard = false } = {}) {
      const cleaned = String(token || "").trim();
      if (!cleaned || !codeInputEl || codeInputEl.disabled) return;
      rawLoginToken = cleaned;
      codeInputEl.value = maskTokenPreview(rawLoginToken);
      if (autoVerifyTimer) clearTimeout(autoVerifyTimer);
      const metaEl = document.getElementById("login-meta");
      if (metaEl && rawLoginToken) {
        if (fromClipboard) {
          metaEl.textContent = state.lang === "vi" ? "Đã nhận mã từ clipboard — đang xác thực…" : "Detected code from clipboard — verifying…";
          metaEl.classList.remove("is-error", "is-success", "hidden");
          metaEl.classList.add("is-verifying");
        } else {
          metaEl.textContent = "";
          metaEl.classList.remove("is-error", "is-success");
          metaEl.classList.add("is-verifying", "hidden");
        }
      }
      if (rawLoginToken) {
        const verifyBtn = document.getElementById("login-verify-btn");
        if (verifyBtn) {
          verifyBtn.innerHTML = `<span class="spinner-inline" aria-hidden="true"></span>Auto…`;
        }
        autoVerifyTimer = setTimeout(() => {
          autoVerifyTimer = null;
          if (state.activeLoginId && !codeInputEl.disabled) {
            loginInputFormEl?.requestSubmit();
          }
        }, delayMs);
      }
    }
    state.applyActiveLoginToken = codeInputEl ? applyLoginToken : null;

    codeInputEl?.addEventListener("paste", (e) => {
      const pasted = e.clipboardData?.getData("text");
      if (!pasted) return;
      e.preventDefault();
      applyLoginToken(pasted, { delayMs: 1000 });
    });

    codeInputEl?.addEventListener("input", () => {
      if (autoVerifyTimer) {
        clearTimeout(autoVerifyTimer);
        autoVerifyTimer = null;
      }
      rawLoginToken = codeInputEl.value;
    });

    document.getElementById("add-account-modal")?.addEventListener("click", (e) => {
      if (e.target.id === "add-account-modal") {
        document.getElementById("stop-login-btn")?.click();
      }
    });

    document.getElementById("stop-login-btn")?.addEventListener("click", () => {
      if (autoVerifyTimer) {
        clearTimeout(autoVerifyTimer);
        autoVerifyTimer = null;
      }
      rawLoginToken = "";
      stopActiveLogin();
      state.loginProfileId = null;
      state.addAccountModal = null;
      syncAddAccountModal();
      cleanupPendingNewProfile();
      renderDetail();
    });

    loginInputFormEl?.addEventListener("submit", async (e) => {
      e.preventDefault();
      if (autoVerifyTimer) {
        clearTimeout(autoVerifyTimer);
        autoVerifyTimer = null;
      }
      const loginId = state.activeLoginId;
      const inputEl = document.getElementById("login-code-input");
      const verifyBtn = document.getElementById("login-verify-btn");
      const metaEl = document.getElementById("login-meta");
      const consoleEl = document.getElementById("login-console");
      if (!loginId || !inputEl) return;
      const val = (rawLoginToken || inputEl.value).trim();
      inputEl.disabled = true;
      if (verifyBtn) {
        verifyBtn.disabled = true;
        verifyBtn.innerHTML = `<span class="spinner-inline" aria-hidden="true"></span>Verifying…`;
      }
      if (metaEl) {
        metaEl.textContent = "Verifying authorization…";
        metaEl.classList.remove("is-error", "is-success");
        metaEl.classList.add("is-verifying");
      }
      try {
        await apiJSON(`/api/login/${encodeURIComponent(loginId)}/input`, {
          method: "POST",
          body: JSON.stringify({ input: val }),
        });
        rawLoginToken = "";
        inputEl.value = "";
        if (consoleEl) {
          consoleEl.textContent += (val ? "[sent auth code]\n" : "[sent Enter]\n");
          consoleEl.scrollTop = consoleEl.scrollHeight;
        }
      } catch (err) {
        inputEl.disabled = false;
        if (verifyBtn) {
          verifyBtn.disabled = false;
          verifyBtn.textContent = "Verify";
        }
        if (metaEl) {
          metaEl.textContent = err.message || "Verification failed";
          metaEl.classList.remove("is-verifying");
          metaEl.classList.add("is-error");
        }
        showToast(err.message);
      }
    });
  }

  async function loadProfilesAndHistory(id, refresh = false) {
    if (refresh) {
      state.refreshingProfiles.add(id);
      if (state.selectedId === id && state.detailTab === "accounts") renderDetail();
    }
    try {
      const profUrl = `/api/runtimes/${encodeURIComponent(id)}/profiles${refresh ? "?refresh=1" : ""}`;
      const [profData, histData] = await Promise.all([
        apiJSON(profUrl),
        apiJSON(`/api/login-history?runtime=${encodeURIComponent(id)}&limit=30`),
      ]);
      state.profilesByRuntime.set(id, profData);
      state.historyByRuntime.set(id, histData.history || []);
    } catch (err) {
      if (refresh && err?.status !== 401) {
        showToast(err?.message || "Failed to refresh account usage");
      }
    } finally {
      if (refresh) state.refreshingProfiles.delete(id);
      if (state.selectedId === id) renderDetail();
    }
  }

  function stopActiveLogin() {
    state.loginRunSeq += 1;
    if (state.activeLoginDelayTimer) {
      clearInterval(state.activeLoginDelayTimer);
      state.activeLoginDelayTimer = null;
    }
    if (typeof state.activeLoginDelayCancel === "function") {
      const cancel = state.activeLoginDelayCancel;
      state.activeLoginDelayCancel = null;
      cancel();
    }
    if (state.activeLoginAbort) {
      state.activeLoginAbort.abort();
      state.activeLoginAbort = null;
    }
    state.activeLoginId = null;
    state.loginAuthUrl = "";
    state.loginInitialClipboard = "";
    state.loginLastAutoClip = "";
  }

  async function readClipboardForLogin(loginId) {
    if (loginId) {
      try {
        const res = await fetch(apiURL(`/api/login/${encodeURIComponent(loginId)}/clipboard`), {
          headers: authHeaders(),
        });
        if (res.ok) {
          const data = await res.json();
          if (typeof data.text === "string") return data.text.trim();
        }
      } catch {
        // Fall through to browser Clipboard API.
      }
    }
    try {
      if (navigator.clipboard?.readText) {
        return (await navigator.clipboard.readText()).trim();
      }
    } catch {
      // Clipboard permission denied or unavailable.
    }
    return "";
  }

  function looksLikeLoginToken(text) {
    const s = String(text || "").trim();
    if (!s || s.length < 12 || s.length > 4096) return false;
    if (s === state.loginInitialClipboard || s === state.loginLastAutoClip || s === state.loginAuthUrl) {
      return false;
    }
    if (/^https?:\/\//i.test(s)) {
      return /[?&](code|state|token|access_token)=/i.test(s) || /^https?:\/\/(localhost|127\.0\.0\.1)(:\d+)?\//i.test(s);
    }
    // Single-line auth code / token (e.g. OAuth authorization code or code#state).
    return !/\s/.test(s) && s.length >= 16;
  }

  let clipCheckTimer = null;
  function scheduleLoginClipboardCheck() {
    if (!state.activeLoginId) return;
    if (clipCheckTimer) clearTimeout(clipCheckTimer);
    clipCheckTimer = setTimeout(async () => {
      clipCheckTimer = null;
      const loginId = state.activeLoginId;
      if (!loginId || typeof state.applyActiveLoginToken !== "function") return;
      const inputEl = document.getElementById("login-code-input");
      if (!inputEl || inputEl.disabled || inputEl.value.trim()) return;
      const text = await readClipboardForLogin(loginId);
      if (!looksLikeLoginToken(text)) return;
      state.loginLastAutoClip = text;
      state.applyActiveLoginToken(text, { delayMs: 600, fromClipboard: true });
    }, 150);
  }

  window.addEventListener("focus", scheduleLoginClipboardCheck);
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) scheduleLoginClipboardCheck();
  });

  async function cleanupPendingNewProfile(runtimeId = null, profileId = null) {
    const pending = state.pendingNewProfile;
    if (!pending) return;
    if (runtimeId && pending.runtimeId !== runtimeId) return;
    if (profileId && pending.profileId !== profileId) return;
    state.pendingNewProfile = null;
    if (state.loginProfileId === pending.profileId) {
      state.loginProfileId = null;
    }
    if (state.addAccountModal?.profileId === pending.profileId) {
      state.addAccountModal = null;
      syncAddAccountModal();
    }
    const cached = state.profilesByRuntime.get(pending.runtimeId);
    if (cached && Array.isArray(cached.profiles)) {
      cached.profiles = cached.profiles.filter((p) => p.id !== pending.profileId);
      if (state.selectedId === pending.runtimeId) {
        renderDetail();
      }
    }
    try {
      await apiJSON(
        `/api/runtimes/${encodeURIComponent(pending.runtimeId)}/profiles/${encodeURIComponent(pending.profileId)}`,
        { method: "DELETE" }
      );
    } catch {
      // Ignore if already deleted or replaced by deduplication.
    }
  }

  async function runProfileLogin(id, profileId, { delayMs = 0 } = {}) {
    stopActiveLogin();
    const runSeq = state.loginRunSeq;
    const panelEl = document.getElementById("login-panel");
    const consoleEl = document.getElementById("login-console");
    const logDetailsEl = document.getElementById("login-log-details");
    const metaEl = document.getElementById("login-meta");
    const urlBarEl = document.getElementById("login-url-bar");
    const inputForm = document.getElementById("login-input-form");
    const verifyStepEl = document.getElementById("login-step-verify");
    const codeInput = document.getElementById("login-code-input");
    const stopBtn = document.getElementById("stop-login-btn");
    if (!panelEl || !consoleEl || !metaEl) return;

    const isModal = Boolean(verifyStepEl);
    panelEl.classList.remove("hidden");
    if (logDetailsEl) logDetailsEl.open = false;
    urlBarEl?.classList.add("hidden");
    if (isModal) {
      verifyStepEl.classList.add("hidden");
    } else {
      inputForm?.classList.add("hidden");
    }
    stopBtn?.classList.remove("hidden");
    consoleEl.textContent = "";
    metaEl.classList.remove("is-error", "is-success", "hidden");

    if (delayMs > 0) {
      let remaining = Math.ceil(delayMs / 1000);
      const formatCountdown = (s) =>
        state.lang === "vi" ? `Mở trình duyệt sau ${s} giây…` : `Opening browser in ${s}s…`;
      metaEl.textContent = formatCountdown(remaining);
      const cancelled = await new Promise((resolve) => {
        let settled = false;
        const finish = (isCancelled) => {
          if (settled) return;
          settled = true;
          if (state.activeLoginDelayTimer) {
            clearInterval(state.activeLoginDelayTimer);
            state.activeLoginDelayTimer = null;
          }
          state.activeLoginDelayCancel = null;
          resolve(isCancelled);
        };
        state.activeLoginDelayCancel = () => finish(true);
        const startedAt = Date.now();
        state.activeLoginDelayTimer = setInterval(() => {
          if (runSeq !== state.loginRunSeq || !state.addAccountModal || state.addAccountModal.profileId !== profileId) {
            finish(true);
            return;
          }
          const left = Math.ceil((delayMs - (Date.now() - startedAt)) / 1000);
          if (left <= 0) {
            finish(false);
          } else if (left !== remaining) {
            remaining = left;
            metaEl.textContent = formatCountdown(remaining);
          }
        }, 200);
      });
      if (cancelled || runSeq !== state.loginRunSeq) return;
    }

    metaEl.textContent = state.lang === "vi" ? "Đang mở trình duyệt…" : "Starting sign-in…";

    const controller = new AbortController();
    state.activeLoginAbort = controller;

    try {
      const res = await fetch(apiURL(`/api/runtimes/${encodeURIComponent(id)}/login`), {
        method: "POST",
        headers: authHeaders({ "Content-Type": "application/json" }),
        body: JSON.stringify({ profileId }),
        signal: controller.signal,
      });
      if (runSeq !== state.loginRunSeq) return;
      if (!res.ok || !res.body) {
        const errData = await res.json().catch(() => ({}));
        throw new Error(errData.error || `HTTP ${res.status}`);
      }
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buf = "";

      while (true) {
        const { done, value } = await reader.read();
        if (done || runSeq !== state.loginRunSeq) break;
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
          if (eventType === "started" && payload.loginId) {
            state.activeLoginId = payload.loginId;
            state.loginLastAutoClip = "";
            readClipboardForLogin(payload.loginId).then((t) => {
              state.loginInitialClipboard = t;
            });
            if (isModal) {
              verifyStepEl.classList.remove("hidden");
              metaEl.textContent = state.lang === "vi" ? "Đã mở trình duyệt — chờ xác thực" : "Browser opened — waiting for sign-in";
              metaEl.classList.remove("hidden");
            } else {
              inputForm?.classList.remove("hidden");
              metaEl.textContent = "";
              metaEl.classList.add("hidden");
            }
            codeInput?.focus();
          } else if (eventType === "chunk") {
            consoleEl.textContent += payload.text || "";
          } else if (eventType === "log") {
            consoleEl.textContent += (payload.line || "") + "\n";
          } else if (eventType === "url" && payload.url && urlBarEl) {
            state.loginAuthUrl = payload.url;
            const btnTone = isModal ? "btn-secondary" : "btn-primary";
            urlBarEl.innerHTML = `
              <div class="login-url-group ${isModal ? "login-url-group-subtle" : ""}">
                <a class="btn ${btnTone} btn-sm login-open-btn" href="${esc(payload.url)}" target="_blank" rel="noreferrer">Open ↗</a>
                <button type="button" class="btn ${btnTone} btn-sm btn-icon-copy login-copy-btn" data-copy-login-url="${esc(payload.url)}" title="Copy sign-in link" aria-label="Copy sign-in link">
                  <svg width="13" height="13" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <rect x="5.5" y="5.5" width="8" height="8" rx="1.5" stroke="currentColor" stroke-width="1.4"/>
                    <path d="M10.5 5.5V3.5A1.5 1.5 0 0 0 9 2H3.5A1.5 1.5 0 0 0 2 3.5V9A1.5 1.5 0 0 0 3.5 10.5H5.5" stroke="currentColor" stroke-width="1.4"/>
                  </svg>
                </button>
              </div>`;
            let openBusy = false;
            urlBarEl.querySelector("a.login-open-btn")?.addEventListener("click", async (ev) => {
              ev.preventDefault();
              if (openBusy) return;
              openBusy = true;
              const u = ev.currentTarget.getAttribute("href") || payload.url;
              try {
                const win = window.open(u, "_blank", "noopener,noreferrer");
                if (!win) {
                  await apiJSON("/api/open-url", {
                    method: "POST",
                    body: JSON.stringify({ url: u }),
                  });
                }
              } catch {
                showToast("Unable to open browser");
              } finally {
                openBusy = false;
              }
            });
            urlBarEl.querySelector("button[data-copy-login-url]")?.addEventListener("click", async (ev) => {
              const u = ev.currentTarget.dataset.copyLoginUrl || "";
              try {
                await navigator.clipboard.writeText(u);
                showToast("Copied sign-in link");
              } catch {
                showToast("Unable to copy link");
              }
            });
            urlBarEl.classList.remove("hidden");
          } else if (eventType === "error") {
            consoleEl.textContent += `[error] ${payload.message || "Unknown error"}\n`;
            metaEl.textContent = payload.message || "Sign-in failed";
            metaEl.classList.remove("hidden", "is-verifying");
            metaEl.classList.add("is-error");
            if (codeInput) codeInput.disabled = false;
            const verifyBtn = document.getElementById("login-verify-btn");
            if (verifyBtn) {
              verifyBtn.disabled = false;
              verifyBtn.textContent = "Verify";
            }
            if (logDetailsEl) {
              logDetailsEl.classList.remove("hidden");
              logDetailsEl.open = true;
            }
          } else if (eventType === "done") {
            state.activeLoginId = null;
            inputForm?.classList.add("hidden");
            metaEl.classList.remove("is-verifying");
            if (payload.runtime) {
              const idx = state.runtimes.findIndex((r) => r.id === id);
              if (idx >= 0) state.runtimes[idx] = payload.runtime;
            }
            if (Array.isArray(payload.profiles)) {
              const existingProf = state.profilesByRuntime.get(id) || {};
              state.profilesByRuntime.set(id, {
                ...existingProf,
                activeProfileId: payload.runtime?.activeProfileId || existingProf.activeProfileId,
                profiles: payload.profiles,
              });
            }
            if (payload.ok) {
              if (state.pendingNewProfile?.profileId === profileId) {
                state.pendingNewProfile = null;
              }
              if (state.addAccountModal?.profileId === profileId) {
                state.addAccountModal = null;
                syncAddAccountModal();
              }
              metaEl.textContent = "Signed in";
              metaEl.classList.remove("hidden");
              metaEl.classList.add("is-success");
              state.loginProfileId = null;
              showToast("Signed in successfully");
              renderDetail();
            } else if (state.pendingNewProfile?.profileId === profileId) {
              showToast(payload.error ? `Sign-in failed: ${payload.error}` : "Sign-in failed");
              await cleanupPendingNewProfile(id, profileId);
              renderDetail();
            } else {
              metaEl.textContent = payload.error ? `Failed: ${payload.error}` : "Sign-in failed";
              metaEl.classList.remove("hidden");
              metaEl.classList.add("is-error");
              if (logDetailsEl) {
                logDetailsEl.classList.remove("hidden");
                logDetailsEl.open = true;
              }
              if (stopBtn) {
                stopBtn.title = "Close";
                stopBtn.setAttribute("aria-label", "Close");
              }
            }
            loadProfilesAndHistory(id, true);
          }
          consoleEl.scrollTop = consoleEl.scrollHeight;
        }
      }
    } catch (err) {
      if (runSeq !== state.loginRunSeq) return;
      if (state.pendingNewProfile?.profileId === profileId) {
        if (err.name !== "AbortError") {
          showToast(err.message || "Sign-in failed");
        }
        await cleanupPendingNewProfile(id, profileId);
        renderDetail();
      } else if (err.name === "AbortError") {
        metaEl.textContent = "Cancelled";
      } else {
        consoleEl.textContent += `[error] ${err.message}\n`;
        metaEl.textContent = err.message || "Sign-in failed";
        metaEl.classList.add("is-error");
        if (logDetailsEl) {
          logDetailsEl.classList.remove("hidden");
          logDetailsEl.open = true;
        }
        if (stopBtn) {
          stopBtn.title = "Close";
          stopBtn.setAttribute("aria-label", "Close");
        }
      }
    } finally {
      if (state.activeLoginAbort === controller) {
        state.activeLoginAbort = null;
      }
      if (runSeq === state.loginRunSeq) {
        state.activeLoginId = null;
        inputForm?.classList.add("hidden");
      }
    }
  }

  async function selectModel(runtime, model, reasoningLevel) {
    const key = `model:${runtime}`;
    if (isPending(key)) return;
    setPending(key);
    renderDetail();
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
      showToast(
        model
          ? `Default model for ${rt?.name || runtime}: ${model}${reasoningLevel ? ` (${reasoningLevel})` : ""}`
          : `Default model for ${rt?.name || runtime}: Auto`
      );
    } catch (err) {
      showToast(err.message);
    } finally {
      clearPending(key);
      if (state.selectedId === runtime) renderDetail();
    }
  }

  async function runInstallOrUpdate(id, action) {
    const btn = document.getElementById("install-runtime-btn");
    const consoleEl = document.getElementById("install-console");
    const metaEl = document.getElementById("install-meta");
    if (!btn || !consoleEl || !metaEl) return;

    const origBtnHtml = btn.innerHTML;
    btn.disabled = true;
    btn.innerHTML = spinnerHtml();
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
              btn.innerHTML = origBtnHtml;
            }
          }
          consoleEl.scrollTop = consoleEl.scrollHeight;
        }
      }
    } catch (err) {
      consoleEl.textContent += `[error] ${err.message}\n`;
      metaEl.textContent = "Failed";
      btn.disabled = false;
      btn.innerHTML = origBtnHtml;
    }
  }

  async function apiJSON(url, opts = {}) {
    const res = await fetch(apiURL(url), {
      headers: authHeaders({ "Content-Type": "application/json", ...(opts.headers || {}) }),
      ...opts,
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      if (res.status === 401) showAuthModal();
      const err = new Error(data.error || `Request failed (${res.status})`);
      err.status = res.status;
      throw err;
    }
    return data;
  }

  function upsertRuntimeOrdered(rt) {
    const idx = state.runtimes.findIndex((r) => r.id === rt.id);
    if (idx >= 0) {
      state.runtimes[idx] = rt;
    } else {
      state.runtimes.push(rt);
    }
    if (state.runtimeOrder.length) {
      const rank = new Map(state.runtimeOrder.map((id, i) => [id, i]));
      state.runtimes.sort((a, b) => (rank.get(a.id) ?? 999) - (rank.get(b.id) ?? 999));
    }
  }

  async function loadRuntimes(recheck = false) {
    if (state.activeLoadAbort) {
      state.activeLoadAbort.abort();
      state.activeLoadAbort = null;
    }
    const controller = new AbortController();
    state.activeLoadAbort = controller;
    state.loadingRuntimes = true;
    refreshBtn.classList.add("spinning");

    const seenIds = new Set();
    try {
      const res = await fetch(apiURL(`/api/runtimes/stream?recheck=${recheck ? "true" : "false"}`), {
        headers: authHeaders({ Accept: "text/event-stream" }),
        signal: controller.signal,
      });
      if (!res.ok || !res.body) {
        const errData = await res.json().catch(() => ({}));
        const err = new Error(errData.error || `Request failed (${res.status})`);
        err.status = res.status;
        throw err;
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
          if (eventType === "meta") {
            state.runtimeOrder = Array.isArray(payload.order) ? payload.order : [];
            state.selection = payload.selection || null;
            state.allowToggle = Boolean(payload.host?.allowToggle);
            state.scopedApp = payload.host?.scopedApp || "";
            pickerEl?.refreshSelection?.();
          } else if (eventType === "runtime" && payload.id) {
            seenIds.add(payload.id);
            upsertRuntimeOrdered(payload);
            renderList();
            if (state.selectedId === payload.id) renderDetail();
          }
        }
      }

      if (seenIds.size > 0) {
        state.runtimes = state.runtimes.filter((r) => seenIds.has(r.id));
      }
    } catch (err) {
      if (err.status === 401) {
        showAuthModal();
        if (state.runtimes.length === 0) {
          runtimeCard.innerHTML = `<div class="loading-row">${esc(state.lang === "vi" ? "Cần đăng nhập để tiếp tục." : "Authentication required.")}</div>`;
        }
      } else if (err.name !== "AbortError" && state.runtimes.length === 0) {
        runtimeCard.innerHTML = `<div class="loading-row">Failed to load runtimes: ${esc(err.message)}</div>`;
      }
    } finally {
      if (state.activeLoadAbort === controller) {
        state.activeLoadAbort = null;
        state.loadingRuntimes = false;
        refreshBtn.classList.remove("spinning");
        const settingsOpen = !document.getElementById("settings-view")?.classList.contains("hidden");
        if (isSplitViewport() && !state.selectedId && !settingsOpen && state.runtimes.length > 0) {
          const firstRt = getSortedRuntimes()[0];
          openDetail(firstRt.id, "accounts");
        } else {
          if (state.runtimes.length > 0) renderList();
          if (state.selectedId) renderDetail();
        }
      }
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

  function syncModalScrollLock() {
    const anyOpen = [
      acpModal,
      document.getElementById("tunnel-modal"),
      document.getElementById("about-modal"),
      document.getElementById("auth-modal"),
      document.getElementById("security-modal"),
      document.getElementById("accounts-prefs-modal"),
      document.getElementById("add-account-modal"),
    ].some((el) => el && !el.classList.contains("hidden"));
    document.body.classList.toggle("modal-open", anyOpen);
  }

  const accountsPrefsModal = document.getElementById("accounts-prefs-modal");
  function openAccountsPrefsModal(rt) {
    if (!accountsPrefsModal || !rt) return;
    const titleEl = document.getElementById("accounts-prefs-title");
    const bodyEl = document.getElementById("accounts-prefs-body");
    const isVi = state.lang === "vi";
    if (titleEl) titleEl.textContent = isVi ? "Tuỳ chọn tài khoản" : "Account Options";

    const renderBody = () => {
      if (!bodyEl) return;
      const profState = state.profilesByRuntime.get(rt.id) || {};
      const smartSort = Boolean(profState.smartSort);
      const autoSwitch = Boolean(profState.autoSwitch);
      const busySmart = isPending(`smartSort:${rt.id}`);
      const busyAuto = isPending(`autoSwitch:${rt.id}`);
      bodyEl.innerHTML = `
        <label class="prefs-sheet-row">
          <div>
            <div class="prefs-sheet-title">${busySmart ? spinnerHtml() : ""}${esc(t("smartSort"))}</div>
            <div class="prefs-sheet-sub">${esc(isVi ? "Tự động sắp xếp theo tài khoản sắp hồi hạn mức sớm nhất" : "Automatically sort by earliest quota reset")}</div>
          </div>
          <span class="switch">
            <input id="modal-smart-sort-input" type="checkbox" ${smartSort ? "checked" : ""} ${busySmart ? "disabled" : ""} />
            <span class="slider"></span>
          </span>
        </label>
        <div class="account-menu-sep" role="separator"></div>
        <label class="prefs-sheet-row">
          <div>
            <div class="prefs-sheet-title">${busyAuto ? spinnerHtml() : ""}${esc(t("autoSwitch"))}</div>
            <div class="prefs-sheet-sub">${esc(isVi ? "Tự động chuyển sang tài khoản kế tiếp khi chạm 100% hạn mức" : "Auto-switch in priority order when quota hits 100%")}</div>
          </div>
          <span class="switch">
            <input id="modal-auto-switch-input" type="checkbox" ${autoSwitch ? "checked" : ""} ${busyAuto ? "disabled" : ""} />
            <span class="slider"></span>
          </span>
        </label>
      `;

      document.getElementById("modal-smart-sort-input")?.addEventListener("change", async (e) => {
        const key = `smartSort:${rt.id}`;
        if (isPending(key)) return;
        const nextEnabled = Boolean(e.currentTarget.checked);
        const ps = state.profilesByRuntime.get(rt.id) || {};
        setPending(key);
        renderBody();
        try {
          const data = await apiJSON(`/api/runtimes/${encodeURIComponent(rt.id)}/profiles/smart-sort`, {
            method: "PUT",
            body: JSON.stringify({ enabled: nextEnabled }),
          });
          state.profilesByRuntime.set(rt.id, {
            ...ps,
            smartSort: Boolean(data.smartSort),
            activeProfileId: data.activeProfileId || ps.activeProfileId,
            profiles: data.profiles || ps.profiles,
          });
          if (data.runtimeView) {
            const idx = state.runtimes.findIndex((r) => r.id === rt.id);
            if (idx >= 0) state.runtimes[idx] = data.runtimeView;
          }
          showToast(data.switchedTo ? `Auto-switched to ${(data.switchedTo.account || data.switchedTo.label)}` : (nextEnabled ? "Smart sort enabled" : "Manual sort unlocked"));
        } catch (err) {
          showToast(err.message);
        } finally {
          clearPending(key);
          renderBody();
          if (state.selectedId === rt.id) renderDetail();
        }
      });

      document.getElementById("modal-auto-switch-input")?.addEventListener("change", async (e) => {
        const key = `autoSwitch:${rt.id}`;
        if (isPending(key)) return;
        const nextEnabled = Boolean(e.currentTarget.checked);
        const ps = state.profilesByRuntime.get(rt.id) || {};
        setPending(key);
        renderBody();
        try {
          const data = await apiJSON(`/api/runtimes/${encodeURIComponent(rt.id)}/profiles/auto-switch`, {
            method: "PUT",
            body: JSON.stringify({ enabled: nextEnabled }),
          });
          state.profilesByRuntime.set(rt.id, {
            ...ps,
            autoSwitch: Boolean(data.autoSwitch),
            activeProfileId: data.activeProfileId || ps.activeProfileId,
            profiles: data.profiles || ps.profiles,
          });
          if (data.runtimeView) {
            const idx = state.runtimes.findIndex((r) => r.id === rt.id);
            if (idx >= 0) state.runtimes[idx] = data.runtimeView;
          }
          showToast(data.switchedTo ? `Auto-switched to ${(data.switchedTo.account || data.switchedTo.label)}` : (nextEnabled ? "Auto switch enabled" : "Auto switch disabled"));
        } catch (err) {
          showToast(err.message);
        } finally {
          clearPending(key);
          renderBody();
          if (state.selectedId === rt.id) renderDetail();
        }
      });
    };

    renderBody();
    accountsPrefsModal.classList.remove("hidden");
    syncModalScrollLock();
  }
  function closeAccountsPrefsModal() {
    accountsPrefsModal?.classList.add("hidden");
    syncModalScrollLock();
  }
  document.getElementById("accounts-prefs-close")?.addEventListener("click", closeAccountsPrefsModal);
  accountsPrefsModal?.addEventListener("click", (e) => {
    if (e.target === accountsPrefsModal) closeAccountsPrefsModal();
  });

  function openAcpModal() {
    acpForm.reset();
    acpFormError.classList.add("hidden");
    acpModal.classList.remove("hidden");
    syncModalScrollLock();
  }

  function closeAcpModal() {
    acpModal.classList.add("hidden");
    syncModalScrollLock();
  }

  document.getElementById("acp-modal-close").addEventListener("click", closeAcpModal);
  document.getElementById("acp-cancel-btn").addEventListener("click", closeAcpModal);
  acpModal.addEventListener("click", (e) => {
    if (e.target === acpModal) closeAcpModal();
  });

  acpForm.addEventListener("submit", async (e) => {
    e.preventDefault();
    acpFormError.classList.add("hidden");
    const submitBtn = acpForm.querySelector('button[type="submit"]');
    const cancelBtn = document.getElementById("acp-cancel-btn");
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
    const restore = setButtonPending(submitBtn, state.lang === "vi" ? "Đang thêm…" : "Adding…");
    if (cancelBtn) cancelBtn.disabled = true;
    try {
      await apiJSON("/api/runtimes/acp", { method: "POST", body: JSON.stringify(body) });
      closeAcpModal();
      await loadRuntimes(false);
      showToast(`Added ${body.name}`);
    } catch (err) {
      acpFormError.textContent = err.message;
      acpFormError.classList.remove("hidden");
    } finally {
      restore();
      if (cancelBtn) cancelBtn.disabled = false;
    }
  });

  const headerMoreBtn = document.getElementById("header-more-btn");
  const headerMoreMenu = document.getElementById("header-more-menu");

  function closeHeaderMoreMenu() {
    if (!headerMoreMenu) return;
    headerMoreMenu.classList.add("hidden");
    headerMoreBtn?.setAttribute("aria-expanded", "false");
  }

  const settingsView = document.getElementById("settings-view");
  const openSettingsBtn = document.getElementById("open-settings-btn");
  const settingsBackBtn = document.getElementById("settings-back-btn");
  const settingsTsToggle = document.getElementById("settings-ts-toggle");
  const settingsTsCopyBtn = document.getElementById("settings-ts-copy-btn");
  const tunnelForm = document.getElementById("tunnel-form");
  const tunnelServiceInput = document.getElementById("tunnel-service-input");
  const tunnelFormError = document.getElementById("tunnel-form-error");

  function closeHeaderMoreMenu() {
    // Kept as a no-op helper for callers.
  }

  function openSettingsModal(updateHash = true) {
    if (!settingsView) return;
    stopActiveTest();
    stopActiveLogin();
    state.selectedId = null;
    state.openMenuProfileId = null;
    applyStaticI18n();
    tunnelFormError?.classList.add("hidden");

    if (isSplitViewport()) {
      listView.classList.remove("hidden");
    } else {
      listView.classList.add("hidden");
    }
    detailView.classList.add("hidden");
    settingsView.classList.remove("hidden");
    document.getElementById("sidebar-settings-btn")?.classList.add("active");
    renderList();
    if (updateHash) {
      history.replaceState(null, "", "#settings");
    }
    window.scrollTo(0, 0);

    apiJSON("/api/tunnel").then((d) => {
      headerTunnelState = {
        running: Boolean(d.running),
        url: d.url || "",
        service: d.service || "",
        installed: d.installed !== false,
        busy: false,
      };
      if (tunnelServiceInput) tunnelServiceInput.value = d.service || "";
      updateHeaderTunnelUI();
    }).catch(() => {});

    apiJSON("/api/app-update").then((info) => {
      const verVal = document.getElementById("about-version-val");
      if (verVal && info.currentVersion) {
        verVal.textContent = "v" + info.currentVersion;
      }
    }).catch(() => {});
  }

  function closeSettingsModal(updateHash = true) {
    if (!settingsView || settingsView.classList.contains("hidden")) return;
    settingsView.classList.add("hidden");
    document.getElementById("sidebar-settings-btn")?.classList.remove("active");
    if (isSplitViewport() && state.runtimes.length > 0) {
      const firstRt = getSortedRuntimes()[0];
      openDetail(firstRt.id, "accounts");
      return;
    }
    detailView.classList.add("hidden");
    listView.classList.remove("hidden");
    if (updateHash) {
      writeNavHash(null, "accounts");
    }
    renderList();
  }

  openSettingsBtn?.addEventListener("click", () => openSettingsModal(true));
  document.getElementById("sidebar-settings-btn")?.addEventListener("click", () => openSettingsModal(true));
  document.getElementById("sidebar-acp-btn")?.addEventListener("click", openAcpModal);
  settingsBackBtn?.addEventListener("click", () => closeSettingsModal(true));

  settingsTsToggle?.addEventListener("change", async (e) => {
    const nextEnabled = Boolean(e.currentTarget.checked);
    headerTunnelState.busy = true;
    updateHeaderTunnelUI();
    try {
      const d = await apiJSON("/api/tunnel", {
        method: "POST",
        body: JSON.stringify({ enabled: nextEnabled }),
      });
      headerTunnelState = {
        running: Boolean(d.running),
        url: d.url || "",
        service: d.service || "",
        installed: d.installed !== false,
        busy: false,
      };
      if (tunnelServiceInput && d.service) tunnelServiceInput.value = d.service;
      updateHeaderTunnelUI();
      if (headerTunnelState.running && headerTunnelState.url) {
        try {
          await navigator.clipboard.writeText(headerTunnelState.url);
          showToast(state.lang === "vi" ? "Đã bật Tailscale & copy link" : "Tailscale enabled & URL copied");
        } catch {
          showToast(state.lang === "vi" ? "Đã bật Tailscale" : "Tailscale enabled");
        }
      } else {
        showToast(state.lang === "vi" ? "Đã tắt Tailscale" : "Tailscale disabled");
      }
    } catch (err) {
      headerTunnelState.busy = false;
      updateHeaderTunnelUI();
      showToast(err.message);
    }
  });

  settingsTsCopyBtn?.addEventListener("click", async () => {
    if (!headerTunnelState.url) return;
    try {
      await navigator.clipboard.writeText(headerTunnelState.url);
      showToast(state.lang === "vi" ? "Đã copy link Tailscale" : "Copied Tailscale URL");
    } catch {
      showToast("Unable to copy URL");
    }
  });

  tunnelForm?.addEventListener("submit", async (e) => {
    e.preventDefault();
    tunnelFormError?.classList.add("hidden");
    const saveBtn = document.getElementById("tunnel-save-btn");
    const svc = (tunnelServiceInput?.value || "").trim();
    const restore = setButtonPending(saveBtn, state.lang === "vi" ? "Đang lưu…" : "Saving…");
    try {
      const d = await apiJSON("/api/tunnel", {
        method: "POST",
        body: JSON.stringify({ service: svc }),
      });
      headerTunnelState = {
        running: Boolean(d.running),
        url: d.url || "",
        service: d.service || "",
        installed: d.installed !== false,
        busy: false,
      };
      updateHeaderTunnelUI();
      showToast(
        d.service
          ? (state.lang === "vi" ? `Đã lưu Tailscale Service: ${d.service}` : `Saved Tailscale Service: ${d.service}`)
          : (state.lang === "vi" ? "Đã chuyển sang tên miền Tailscale mặc định của máy" : "Switched to device Tailscale hostname")
      );
    } catch (err) {
      if (tunnelFormError) {
        tunnelFormError.textContent = err.message;
        tunnelFormError.classList.remove("hidden");
      }
    } finally {
      restore();
    }
  });

  document.querySelectorAll("button[data-set-lang]").forEach((btn) => {
    btn.addEventListener("click", () => {
      setLang(btn.dataset.setLang);
    });
  });

  document.getElementById("header-update-btn")?.addEventListener("click", async (e) => {
    const btn = e.currentTarget;
    const isVi = state.lang === "vi";
    btn.disabled = true;
    btn.textContent = isVi ? "Đang kiểm tra…" : "Checking…";
    try {
      const info = await apiJSON("/api/app-update");
      const verVal = document.getElementById("about-version-val");
      if (verVal && info.currentVersion) {
        verVal.textContent = "v" + info.currentVersion;
      }
      if (!info.updateAvailable) {
        btn.disabled = false;
        btn.textContent = isVi ? "Đã mới nhất" : "Up to date";
        showToast(isVi ? `Đã mới nhất (v${info.latestVersion || info.currentVersion})` : `Up to date (v${info.latestVersion || info.currentVersion})`);
        return;
      }
      btn.textContent = isVi ? `Đang tải v${info.latestVersion}…` : `Updating to v${info.latestVersion}…`;
      const res = await apiJSON("/api/app-update", { method: "POST" });
      btn.disabled = false;
      btn.textContent = isVi ? `Đã tải v${res.latestVersion}` : `Updated to v${res.latestVersion}`;
      showToast(res.message || btn.textContent);
    } catch (err) {
      btn.disabled = false;
      btn.textContent = isVi ? "Kiểm tra cập nhật" : "Check for Updates";
      showToast(err.message);
    }
  });

  document.addEventListener("click", (e) => {
    if (state.openMenuProfileId && !e.target.closest(".account-menu-wrap")) {
      state.openMenuProfileId = null;
      if (state.selectedId) renderDetail();
    }
  });

  const runtimeSwitcherModal = document.getElementById("runtime-switcher-modal");
  const runtimeSwitcherBody = document.getElementById("runtime-switcher-body");

  function closeRuntimeSwitcherModal() {
    runtimeSwitcherModal?.classList.add("hidden");
    syncModalScrollLock();
  }

  function openRuntimeSwitcherModal() {
    if (!runtimeSwitcherModal || !runtimeSwitcherBody) return;
    const isVi = state.lang === "vi";
    const titleEl = document.getElementById("runtime-switcher-title");
    if (titleEl) titleEl.textContent = isVi ? "Chuyển Runtime" : "Switch Runtime";

    const availabilityRank = (r) => (!r.installed ? 2 : hasDiagnostic(r, "runtime-incompatible") ? 1 : 0);
    const sorted = [...state.runtimes].sort((a, b) => {
      const d = availabilityRank(a) - availabilityRank(b);
      if (d !== 0) return d;
      return String(a.name || a.id).localeCompare(String(b.name || b.id), undefined, { sensitivity: "base" });
    });

    const itemsHtml = sorted
      .map((r) => {
        const active = r.id === state.selectedId;
        const health = runtimeHealthInfo(r);
        const dotTone = runtimeSignedInDotTone(r);
        const pctHtml = health.maxPct != null ? `<span class="sidebar-pct">${health.maxPct}%</span>` : "";
        return `<button type="button" class="switcher-item ${active ? "active" : ""}" data-switch-rt="${esc(r.id)}">
          <div class="switcher-item-lead">
            <div class="brand-icon">${brandIcon(r.id)}</div>
            <div class="switcher-item-text">
              <div class="switcher-item-name">${esc(r.name)}</div>
              <div class="switcher-item-sub mono">${esc(r.version ? `v${r.version}` : health.label)}</div>
            </div>
          </div>
          <div class="switcher-item-right">
            ${pctHtml}
            ${dotTone ? `<span class="sidebar-dot sidebar-dot-${dotTone}" aria-hidden="true"></span>` : ""}
          </div>
        </button>`;
      })
      .join("");

    runtimeSwitcherBody.innerHTML = `${itemsHtml}
      <div class="switcher-footer-sep"></div>
      <div class="switcher-action-row">
        <button type="button" id="switcher-acp-btn" class="btn btn-secondary btn-sm">+ ${esc(t("customAcpTitle"))}</button>
        <button type="button" id="switcher-settings-btn" class="btn btn-secondary btn-sm">${esc(isVi ? "Cài đặt" : "Settings")}</button>
      </div>`;

    runtimeSwitcherBody.querySelectorAll("button[data-switch-rt]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const nextId = btn.dataset.switchRt;
        closeRuntimeSwitcherModal();
        if (nextId && nextId !== state.selectedId) {
          openDetail(nextId, state.detailTab || "accounts");
        }
      });
    });

    document.getElementById("switcher-acp-btn")?.addEventListener("click", () => {
      closeRuntimeSwitcherModal();
      openAcpModal();
    });
    document.getElementById("switcher-settings-btn")?.addEventListener("click", () => {
      closeRuntimeSwitcherModal();
      openSettingsModal(true);
    });

    runtimeSwitcherModal.classList.remove("hidden");
    syncModalScrollLock();
  }

  // Mobile bottom dock: fixed (non-scrolling) runtime icons + status dots + settings (<=767px).
  function updateDock() {
    const dockEl = document.getElementById("mobile-dock");
    if (!dockEl) return;
    const settingsOpen = !document.getElementById("settings-view")?.classList.contains("hidden");
    const show = !isSplitViewport() && Boolean(state.selectedId || settingsOpen) && state.runtimes.length > 0;
    document.body.classList.toggle("has-dock", show);
    dockEl.classList.toggle("hidden", !show);
    if (!show) {
      dockEl.innerHTML = "";
      return;
    }
    const isVi = state.lang === "vi";
    const sorted = getSortedRuntimes();
    const MAX_ITEMS = 4;
    const overflow = sorted.length > MAX_ITEMS;
    const shown = overflow ? sorted.slice(0, MAX_ITEMS - 1) : sorted;
    const items = shown.map((r) => {
      const active = !settingsOpen && r.id === state.selectedId;
      const dotTone = runtimeSignedInDotTone(r);
      return `<button type="button" class="dock-btn ${active ? "active" : ""}" data-dock-rt="${esc(r.id)}" aria-label="${esc(r.name)}" aria-current="${active ? "page" : "false"}">
        <span class="brand-icon">${brandIcon(r.id)}</span>
        ${dotTone ? `<span class="dock-dot dock-dot-${dotTone}" aria-hidden="true"></span>` : ""}
      </button>`;
    });
    if (overflow) {
      items.push(`<button type="button" class="dock-btn" data-dock-more="1" aria-label="${esc(isVi ? "Thêm runtime" : "More runtimes")}">
        <svg viewBox="0 0 16 16" width="18" height="18" fill="currentColor" aria-hidden="true"><circle cx="3" cy="8" r="1.4"/><circle cx="8" cy="8" r="1.4"/><circle cx="13" cy="8" r="1.4"/></svg>
      </button>`);
    }
    items.push(`<button type="button" class="dock-btn ${settingsOpen ? "active" : ""}" data-dock-settings="1" aria-label="${esc(isVi ? "Cài đặt" : "Settings")}">
      <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/></svg>
    </button>`);
    dockEl.innerHTML = items.join("");
  }

  document.getElementById("mobile-dock")?.addEventListener("click", (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.dataset.dockRt) {
      const settingsOpen = !document.getElementById("settings-view")?.classList.contains("hidden");
      if (btn.dataset.dockRt !== state.selectedId || settingsOpen) {
        openDetail(btn.dataset.dockRt, state.detailTab || "accounts");
      }
    } else if (btn.dataset.dockMore) {
      openRuntimeSwitcherModal();
    } else if (btn.dataset.dockSettings) {
      openSettingsModal(true);
    }
  });

  document.getElementById("runtime-switcher-close")?.addEventListener("click", closeRuntimeSwitcherModal);
  runtimeSwitcherModal?.addEventListener("click", (e) => {
    if (e.target === runtimeSwitcherModal) closeRuntimeSwitcherModal();
  });

  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
      if (state.addAccountModal) {
        document.getElementById("stop-login-btn")?.click();
      }
      closeRuntimeSwitcherModal();
      closeSettingsModal();
      if (state.openMenuProfileId) {
        state.openMenuProfileId = null;
        if (state.selectedId) renderDetail();
      }
    }
  });

  applyStaticI18n();
  refreshBtn.addEventListener("click", () => loadRuntimes(true));

  detailView.addEventListener("click", (e) => {
    const toggleBtn = e.target.closest("[data-toggle-limits]");
    if (!toggleBtn) return;
    e.stopPropagation();
    const id = toggleBtn.getAttribute("data-toggle-limits");
    if (!id) return;
    if (state.limitsExpandedByRuntime.has(id)) {
      state.limitsExpandedByRuntime.delete(id);
    } else {
      state.limitsExpandedByRuntime.add(id);
    }
    renderDetail();
  });

  window.addEventListener("hashchange", () => {
    const nav = readNavHash();
    if (nav.id === "settings") {
      openSettingsModal(false);
      return;
    }
    settingsView?.classList.add("hidden");
    if (!nav.id) {
      if (state.selectedId) closeDetail();
      else {
        detailView.classList.add("hidden");
        listView.classList.remove("hidden");
      }
      return;
    }
    if (nav.id !== state.selectedId || nav.tab !== state.detailTab) {
      openDetail(nav.id, nav.tab);
    }
  });

  // Restore detail or settings route on page refresh before streaming runtime status.
  const initialNav = readNavHash();
  if (initialNav.id === "settings") {
    openSettingsModal(false);
  } else if (initialNav.id) {
    state.selectedId = initialNav.id;
    state.detailTab = initialNav.tab || "accounts";
    state.loadingRuntimes = true;
    if (isSplitViewport()) {
      listView.classList.remove("hidden");
    } else {
      listView.classList.add("hidden");
    }
    detailView.classList.remove("hidden");
    renderDetail();
    loadProfilesAndHistory(initialNav.id, false);
  }

  const authModal = document.getElementById("auth-modal");
  const authForm = document.getElementById("auth-form");
  const authPasswordField = document.getElementById("auth-password-field");
  const authPasswordInput = document.getElementById("auth-password-input");
  const authPasscodeField = document.getElementById("auth-passcode-field");
  const authPasscodeInput = document.getElementById("auth-passcode-input");
  const authTokenField = document.getElementById("auth-token-field");
  const authTokenInput = document.getElementById("auth-token-input");
  const authFormError = document.getElementById("auth-form-error");
  const authSubmitBtn = document.getElementById("auth-submit-btn");
  const headerLogoutBtn = document.getElementById("header-logout-btn");

  const authConfig = { passwordEnabled: false, totpEnabled: false };

  function applyAuthModalFields() {
    const useCustom = authConfig.passwordEnabled || authConfig.totpEnabled;
    authPasswordField?.classList.toggle("hidden", !authConfig.passwordEnabled);
    authPasscodeField?.classList.toggle("hidden", !authConfig.totpEnabled);
    authTokenField?.classList.toggle("hidden", useCustom);
  }

  function showAuthModal(errMsg = "") {
    if (!authModal) return;
    applyAuthModalFields();
    authModal.classList.remove("hidden");
    syncModalScrollLock();
    if (authFormError) {
      if (errMsg) {
        authFormError.textContent = errMsg;
        authFormError.classList.remove("hidden");
      } else {
        authFormError.textContent = "";
        authFormError.classList.add("hidden");
      }
    }
    setTimeout(() => {
      if (authConfig.passwordEnabled) authPasswordInput?.focus();
      else if (authConfig.totpEnabled) authPasscodeInput?.focus();
      else authTokenInput?.focus();
    }, 0);
  }

  function hideAuthModal() {
    if (!authModal) return;
    authModal.classList.add("hidden");
    syncModalScrollLock();
    if (authFormError) {
      authFormError.textContent = "";
      authFormError.classList.add("hidden");
    }
  }

  async function syncAuthStatus() {
    try {
      const res = await fetch(apiURL("/api/auth/status"), { headers: authHeaders() });
      const data = await res.json().catch(() => ({}));
      authConfig.passwordEnabled = Boolean(data.passwordEnabled);
      authConfig.totpEnabled = Boolean(data.totpEnabled);
      applyAuthModalFields();
      if (headerLogoutBtn) {
        const showLogout = Boolean(data.canLogout && !authToken);
        headerLogoutBtn.classList.toggle("hidden", !showLogout);
      }
      if (authModal && !authModal.classList.contains("hidden")) {
        showAuthModal(authFormError?.textContent || "");
      }
    } catch {
      // ignore
    }
  }

  authForm?.addEventListener("submit", async (e) => {
    e.preventDefault();
    const payload = {
      token: String(authTokenInput?.value || "").trim(),
      password: String(authPasswordInput?.value || ""),
      passcode: String(authPasscodeInput?.value || "").trim(),
    };
    if (authSubmitBtn) {
      authSubmitBtn.disabled = true;
      authSubmitBtn.textContent = state.lang === "vi" ? "Đang xác thực…" : "Signing in…";
    }
    if (authFormError) {
      authFormError.textContent = "";
      authFormError.classList.add("hidden");
    }
    try {
      const res = await fetch(apiURL("/api/auth/login"), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        const msg =
          res.status === 401
            ? state.lang === "vi"
              ? "Thông tin đăng nhập không đúng."
              : "Invalid credentials."
            : data.error || `Request failed (${res.status})`;
        showAuthModal(msg);
        return;
      }
      if (authTokenInput) authTokenInput.value = "";
      if (authPasswordInput) authPasswordInput.value = "";
      if (authPasscodeInput) authPasscodeInput.value = "";
      hideAuthModal();
      syncAuthStatus();
      loadRuntimes(true);
      if (state.selectedId) {
        loadProfilesAndHistory(state.selectedId, true);
      }
    } catch (err) {
      showAuthModal(err.message || "Login failed");
    } finally {
      if (authSubmitBtn) {
        authSubmitBtn.disabled = false;
        authSubmitBtn.textContent = state.lang === "vi" ? "Đăng nhập" : "Sign in";
      }
    }
  });

  headerLogoutBtn?.addEventListener("click", async () => {
    closeSettingsModal();
    await fetch(apiURL("/api/auth/logout"), { method: "POST" }).catch(() => {});
    headerLogoutBtn.classList.add("hidden");
    showAuthModal();
  });

  // Sync Split-View (>=768px) <-> Mobile 1-screen (<=767px) and Accounts Table (>=1024px) on resize.
  if (typeof window !== "undefined" && window.matchMedia) {
    const splitMQ = window.matchMedia("(min-width: 768px)");
    const desktopMQ = window.matchMedia("(min-width: 1024px)");
    const onLayoutChange = () => {
      const settingsOpen = !settingsView?.classList.contains("hidden");
      if (splitMQ.matches) {
        listView.classList.remove("hidden");
        if (!state.loadingRuntimes && !state.selectedId && !settingsOpen && state.runtimes.length > 0) {
          const firstRt = getSortedRuntimes()[0];
          openDetail(firstRt.id, "accounts");
          return;
        }
      } else {
        if (state.selectedId || settingsOpen) {
          listView.classList.add("hidden");
        } else {
          listView.classList.remove("hidden");
        }
      }
      renderList();
      if (state.selectedId) renderDetail();
    };
    for (const mq of [splitMQ, desktopMQ]) {
      if (mq.addEventListener) mq.addEventListener("change", onLayoutChange);
      else if (mq.addListener) mq.addListener(onLayoutChange);
    }
  }

  // Load cached runtime status immediately on open; use Refresh / Recheck for forced re-probes.
  syncAuthStatus();
  apiJSON("/api/tunnel").then((d) => {
    headerTunnelState = {
      running: Boolean(d.running),
      url: d.url || "",
      service: d.service || "",
      installed: d.installed !== false,
      busy: false,
    };
    updateHeaderTunnelUI();
  }).catch(() => {});
  loadRuntimes(false);
})();
