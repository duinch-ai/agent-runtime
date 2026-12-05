/**
 * Agent Runtime SDK (Client + Embeddable Web Components)
 *
 * Components:
 *   1. <agent-runtime-manager base-url="..." token="..."></agent-runtime-manager>
 *      Embeds the full Coding Agents Settings UI (discovery, toggles, usage limits,
 *      install/update, model probing, ACP registration, quick test).
 *
 *   2. <agent-model-picker base-url="..." token="..."></agent-model-picker>
 *      Compact chat-bar picker for selecting (runtime, model, reasoningLevel).
 *
 *   3. window.AgentRuntimeClient
 *      Typed JS client for all REST + SSE endpoints.
 */
(function (global) {
  class AgentRuntimeClient {
    constructor(baseUrl = "", options = {}) {
      this.baseUrl = String(baseUrl || "").replace(/\/+$/, "");
      this.token = options.token || "";
      this.appId = options.appId || "";
    }

    _headers(extra = {}) {
      const h = { "Content-Type": "application/json", ...extra };
      if (this.token) h.Authorization = `Bearer ${this.token}`;
      if (this.appId) h["X-Agent-App-ID"] = this.appId;
      return h;
    }

    async _json(path, opts = {}) {
      const res = await fetch(`${this.baseUrl}${path}`, {
        ...opts,
        headers: this._headers(opts.headers || {}),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
      return data;
    }

    listRuntimes(recheck = false) {
      return this._json(`/api/runtimes?recheck=${recheck ? "true" : "false"}`);
    }

    updateRuntime(runtimeId, patch) {
      return this._json(`/api/runtimes/${encodeURIComponent(runtimeId)}`, {
        method: "PATCH",
        body: JSON.stringify(patch),
      });
    }

    setDefaultRuntime(runtimeId) {
      return this._json(`/api/runtimes/${encodeURIComponent(runtimeId)}/default`, {
        method: "POST",
      });
    }

    getAllModels(recheck = false) {
      return this._json(`/api/models?recheck=${recheck ? "true" : "false"}`);
    }

    getRuntimeModels(runtimeId, recheck = false) {
      return this._json(
        `/api/runtimes/${encodeURIComponent(runtimeId)}/models?recheck=${recheck ? "true" : "false"}`
      );
    }

    getSelection() {
      return this._json("/api/selection");
    }

    setSelection(selection) {
      return this._json("/api/selection", {
        method: "PUT",
        body: JSON.stringify(selection),
      });
    }

    registerAcpAgent(spec) {
      return this._json("/api/runtimes/acp", {
        method: "POST",
        body: JSON.stringify(spec),
      });
    }

    unregisterAcpAgent(runtimeId) {
      return this._json(`/api/runtimes/acp/${encodeURIComponent(runtimeId)}`, {
        method: "DELETE",
      });
    }

    listProfiles(runtimeId, { refresh = false } = {}) {
      const qs = refresh ? "?refresh=1" : "";
      return this._json(`/api/runtimes/${encodeURIComponent(runtimeId)}/profiles${qs}`);
    }

    createProfile(runtimeId, { label, env, activate = false } = {}) {
      return this._json(`/api/runtimes/${encodeURIComponent(runtimeId)}/profiles`, {
        method: "POST",
        body: JSON.stringify({ label, env, activate }),
      });
    }

    captureProfile(runtimeId, { label = "", activate = true } = {}) {
      return this._json(`/api/runtimes/${encodeURIComponent(runtimeId)}/profiles/capture`, {
        method: "POST",
        body: JSON.stringify({ label, activate }),
      });
    }

    updateProfile(runtimeId, profileId, patch) {
      return this._json(
        `/api/runtimes/${encodeURIComponent(runtimeId)}/profiles/${encodeURIComponent(profileId)}`,
        {
          method: "PATCH",
          body: JSON.stringify(patch),
        }
      );
    }

    deleteProfile(runtimeId, profileId) {
      return this._json(
        `/api/runtimes/${encodeURIComponent(runtimeId)}/profiles/${encodeURIComponent(profileId)}`,
        { method: "DELETE" }
      );
    }

    switchProfile(runtimeId, profileId) {
      return this._json(
        `/api/runtimes/${encodeURIComponent(runtimeId)}/profiles/${encodeURIComponent(profileId)}/switch`,
        { method: "POST" }
      );
    }

    logoutProfile(runtimeId, profileId) {
      return this._json(
        `/api/runtimes/${encodeURIComponent(runtimeId)}/profiles/${encodeURIComponent(profileId)}/logout`,
        { method: "POST" }
      );
    }

    loginRuntime(runtimeId, { profileId = "" } = {}, onEvent, signal) {
      return this._streamSSE(
        `/api/runtimes/${encodeURIComponent(runtimeId)}/login`,
        { profileId },
        onEvent,
        signal
      );
    }

    sendLoginInput(loginId, input) {
      return this._json(`/api/login/${encodeURIComponent(loginId)}/input`, {
        method: "POST",
        body: JSON.stringify({ input }),
      });
    }

    getLoginHistory(runtimeId = "", limit = 50) {
      const params = new URLSearchParams({ limit: String(limit) });
      if (runtimeId) params.set("runtime", runtimeId);
      return this._json(`/api/login-history?${params.toString()}`);
    }

    clearLoginHistory(runtimeId = "") {
      const qs = runtimeId ? `?runtime=${encodeURIComponent(runtimeId)}` : "";
      return this._json(`/api/login-history${qs}`, { method: "DELETE" });
    }

    async _streamSSE(path, body, onEvent, signal) {
      const res = await fetch(`${this.baseUrl}${path}`, {
        method: "POST",
        headers: this._headers(),
        body: JSON.stringify(body || {}),
        signal,
      });
      if (!res.ok || !res.body) {
        const data = await res.json().catch(() => ({}));
        throw new Error(data.error || `HTTP ${res.status}`);
      }
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buf = "";
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buf += decoder.decode(value, { stream: true });
        const frames = buf.split("\n\n");
        buf = frames.pop() || "";
        for (const frame of frames) {
          let event = "message";
          let dataStr = "";
          for (const line of frame.split("\n")) {
            if (line.startsWith("event:")) event = line.slice(6).trim();
            else if (line.startsWith("data:")) dataStr += line.slice(5).trim();
          }
          if (!dataStr) continue;
          try {
            onEvent?.(event, JSON.parse(dataStr));
          } catch {
            onEvent?.(event, dataStr);
          }
        }
      }
    }

    installRuntime(runtimeId, action = "install", onEvent, signal) {
      return this._streamSSE(
        `/api/runtimes/${encodeURIComponent(runtimeId)}/install`,
        { action },
        onEvent,
        signal
      );
    }

    testRuntime(runtimeId, { model = "", reasoningLevel = "", prompt = "" } = {}, onEvent, signal) {
      return this._streamSSE(
        `/api/runtimes/${encodeURIComponent(runtimeId)}/test`,
        { model, reasoningLevel, prompt },
        onEvent,
        signal
      );
    }
  }

  class AgentRuntimeManagerElement extends HTMLElement {
    static get observedAttributes() {
      return ["base-url", "token", "app", "height"];
    }

    constructor() {
      super();
      this.attachShadow({ mode: "open" });
    }

    connectedCallback() {
      this._render();
    }

    attributeChangedCallback() {
      if (this.isConnected) this._render();
    }

    _render() {
      const baseUrl = String(this.getAttribute("base-url") || "").replace(/\/+$/, "");
      const token = this.getAttribute("token") || "";
      const app = this.getAttribute("app") || "";
      const height = this.getAttribute("height") || "620px";
      const params = new URLSearchParams({ embed: "1" });
      if (token) params.set("token", token);
      if (app) params.set("app", app);
      const src = `${baseUrl}/?${params.toString()}`;

      this.shadowRoot.innerHTML = `
        <style>
          :host { display: block; width: 100%; }
          iframe { width: 100%; height: ${height}; border: 0; background: transparent; display: block; }
        </style>
        <iframe src="${src}" allow="clipboard-write"></iframe>
      `;
    }
  }

  if (!customElements.get("agent-runtime-manager")) {
    customElements.define("agent-runtime-manager", AgentRuntimeManagerElement);
  }
  global.AgentRuntimeClient = AgentRuntimeClient;
})(window);
