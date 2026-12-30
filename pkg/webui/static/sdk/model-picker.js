/**
 * Embeddable Agent Runtime Model Picker & JS Client SDK
 *
 * Usage in any web app (HTML / React / Vue / Electron / Tauri):
 *   <script src="http://127.0.0.1:4317/sdk/model-picker.js"></script>
 *   <agent-model-picker base-url="http://127.0.0.1:4317"></agent-model-picker>
 *
 * Listen for selection changes:
 *   picker.addEventListener("change", (e) => {
 *     // e.detail = { runtime, model, reasoningLevel }
 *   });
 */
(function (global) {
  class AgentRuntimeClient {
    constructor(baseUrl = "") {
      this.baseUrl = String(baseUrl || "").replace(/\/+$/, "");
    }

    async _json(path, opts = {}) {
      const res = await fetch(`${this.baseUrl}${path}`, {
        headers: { "Content-Type": "application/json", ...(opts.headers || {}) },
        ...opts,
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
      return data;
    }

    listRuntimes(recheck = false) {
      return this._json(`/api/runtimes?recheck=${recheck ? "true" : "false"}`);
    }

    getAllModels(recheck = false) {
      return this._json(`/api/models?recheck=${recheck ? "true" : "false"}`);
    }

    getRuntimeModels(runtimeId, recheck = false) {
      return this._json(`/api/runtimes/${encodeURIComponent(runtimeId)}/models?recheck=${recheck ? "true" : "false"}`);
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
  }

  class AgentModelPicker extends HTMLElement {
    static get observedAttributes() {
      return ["base-url"];
    }

    constructor() {
      super();
      this.attachShadow({ mode: "open" });
      this._open = false;
      this._loading = false;
      this._saving = false;
      this._models = [];
      this._selection = null;
      this._error = "";
      this._onDocClick = (e) => {
        if (!this._open) return;
        if (!e.composedPath().includes(this)) {
          this._open = false;
          this._render();
        }
      };
    }

    get baseUrl() {
      return this.getAttribute("base-url") || "";
    }

    get client() {
      return new AgentRuntimeClient(this.baseUrl);
    }

    get value() {
      return this._selection;
    }

    connectedCallback() {
      document.addEventListener("click", this._onDocClick);
      this._render();
      this.refreshSelection();
    }

    disconnectedCallback() {
      document.removeEventListener("click", this._onDocClick);
    }

    attributeChangedCallback() {
      if (this.isConnected) this.refreshSelection();
    }

    async refreshSelection() {
      try {
        const data = await this.client.getSelection();
        this._selection = data.selection || null;
        this._render();
      } catch {
        // Ignore initial load error if server isn't ready yet.
      }
    }

    async loadModels(recheck = false) {
      this._loading = true;
      this._error = "";
      this._render();
      try {
        const data = await this.client.getAllModels(recheck);
        this._models = data.models || [];
        if (data.selection) this._selection = data.selection;
      } catch (err) {
        this._error = err.message || "Failed to load models";
      } finally {
        this._loading = false;
        this._render();
      }
    }

    async select(runtime, model, reasoningLevel = "") {
      if (this._saving) return;
      this._saving = true;
      this._error = "";
      this._render();
      try {
        const data = await this.client.setSelection({ runtime, model, reasoningLevel });
        this._selection = data.selection;
        this._open = false;
        this.dispatchEvent(
          new CustomEvent("change", {
            detail: this._selection,
            bubbles: true,
            composed: true,
          })
        );
      } catch (err) {
        this._error = err.message;
      } finally {
        this._saving = false;
        this._render();
      }
    }

    _esc(s) {
      return String(s ?? "")
        .replaceAll("&", "&amp;")
        .replaceAll("<", "&lt;")
        .replaceAll(">", "&gt;")
        .replaceAll('"', "&quot;");
    }

    _triggerLabel() {
      if (!this._selection || !this._selection.model) {
        return "Select agent model";
      }
      const match = this._models.find(
        (m) => m.provider === this._selection.runtime && m.id === this._selection.model
      );
      const prov = match?.providerName || this._selection.runtime;
      const name = match?.name || this._selection.model;
      const lvl = this._selection.reasoningLevel ? ` · ${this._selection.reasoningLevel}` : "";
      return `${prov} · ${name}${lvl}`;
    }

    _render() {
      const grouped = new Map();
      for (const m of this._models) {
        const key = m.providerName || m.provider;
        if (!grouped.has(key)) grouped.set(key, []);
        grouped.get(key).push(m);
      }

      const menuBody = this._loading
        ? `<div class="empty">Loading models from enabled agents…</div>`
        : this._error
          ? `<div class="empty err">${this._esc(this._error)}</div>`
          : !this._models.length
            ? `<div class="empty">No models found. Enable at least one agent runtime first.</div>`
            : [...grouped.entries()]
                .map(
                  ([groupName, items]) => `
                  <div class="group-label">${this._esc(groupName)}</div>
                  ${items
                    .map((m) => {
                      const isSel =
                        this._selection &&
                        this._selection.runtime === m.provider &&
                        this._selection.model === m.id;
                      const levels = m.nativeReasoningLevels || [];
                      return `<div class="item ${isSel ? "selected" : ""}" data-rt="${this._esc(m.provider)}" data-model="${this._esc(m.id)}" data-default-lvl="${this._esc(levels[0] || "")}">
                        <div class="item-main">
                          <span class="item-name">${isSel ? "✓ " : ""}${this._esc(m.name)}</span>
                          <span class="item-id">${this._esc(m.id)}</span>
                        </div>
                        ${
                          levels.length
                            ? `<div class="pills">${levels
                                .map((lvl) => {
                                  const active = isSel && this._selection.reasoningLevel === lvl;
                                  return `<button type="button" class="pill ${active ? "active" : ""}" data-pick-rt="${this._esc(m.provider)}" data-pick-model="${this._esc(m.id)}" data-pick-lvl="${this._esc(lvl)}">${this._esc(lvl)}</button>`;
                                })
                                .join("")}</div>`
                            : ""
                        }
                      </div>`;
                    })
                    .join("")}
                `
                )
                .join("");

      this.shadowRoot.innerHTML = `
        <style>
          :host { display: inline-block; position: relative; font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", Inter, system-ui, sans-serif; font-size: 13px; color: var(--arm-text, #f4f4f5); }
          .trigger { display: inline-flex; align-items: center; gap: 8px; padding: 7px 12px; border-radius: 9px; border: 1px solid var(--arm-border, rgba(255,255,255,0.12)); background: var(--arm-surface, #1d1d20); color: inherit; cursor: pointer; font: inherit; }
          .trigger:hover { background: var(--arm-hover, #252529); }
          .dot { width: 7px; height: 7px; border-radius: 50%; background: var(--arm-accent, #3b82f6); }
          .caret { opacity: 0.65; font-size: 11px; }
          .menu { position: absolute; top: calc(100% + 6px); left: 0; min-width: 340px; max-width: 460px; max-height: 360px; overflow-y: auto; background: var(--arm-surface, #1d1d20); border: 1px solid var(--arm-border, rgba(255,255,255,0.14)); border-radius: 12px; box-shadow: 0 14px 36px rgba(0,0,0,0.55); padding: 6px; z-index: 999; }
          .menu-head { display: flex; align-items: center; justify-content: space-between; padding: 4px 8px 6px; border-bottom: 1px solid rgba(255,255,255,0.07); margin-bottom: 4px; font-size: 11.5px; color: #8e8e93; }
          .refresh-btn { background: none; border: none; color: #a1a1aa; cursor: pointer; font-size: 11.5px; padding: 2px 6px; border-radius: 5px; }
          .refresh-btn:hover:not(:disabled) { background: rgba(255,255,255,0.08); color: #fff; }
          .refresh-btn:disabled { opacity: 0.5; cursor: not-allowed; }
          .menu.saving .item { opacity: 0.6; pointer-events: none; }
          .group-label { font-size: 11px; font-weight: 600; text-transform: uppercase; letter-spacing: 0.04em; color: #8e8e93; padding: 8px 8px 4px; }
          .item { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 7px 8px; border-radius: 8px; cursor: pointer; }
          .item:hover { background: rgba(255,255,255,0.05); }
          .item.selected { background: rgba(59,130,246,0.12); }
          .item-main { display: flex; flex-direction: column; min-width: 0; }
          .item-name { font-size: 13px; font-weight: 500; }
          .item-id { font-size: 11px; color: #8e8e93; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
          .pills { display: flex; gap: 4px; flex-wrap: wrap; }
          .pill { border: none; border-radius: 999px; padding: 2px 7px; font-size: 11px; background: rgba(255,255,255,0.08); color: #d4d4d8; cursor: pointer; }
          .pill:hover { background: rgba(255,255,255,0.16); color: #fff; }
          .pill.active { background: var(--arm-accent, #3b82f6); color: #fff; }
          .empty { padding: 14px 10px; color: #8e8e93; text-align: center; font-size: 12.5px; }
          .empty.err { color: #f87171; }
        </style>
        <button class="trigger" type="button" aria-expanded="${this._open}">
          <span class="dot"></span>
          <span>${this._esc(this._triggerLabel())}</span>
          <span class="caret">▾</span>
        </button>
        ${
          this._open
            ? `<div class="menu ${this._saving ? "saving" : ""}">
                <div class="menu-head">
                  <span>Active Agent Model</span>
                  <button class="refresh-btn" type="button" ${this._loading || this._saving ? "disabled" : ""}>${this._loading ? "Refreshing…" : "Refresh"}</button>
                </div>
                ${menuBody}
              </div>`
            : ""
        }
      `;

      this.shadowRoot.querySelector(".trigger")?.addEventListener("click", () => {
        this._open = !this._open;
        this._render();
        if (this._open && !this._models.length && !this._loading) {
          this.loadModels(false);
        }
      });

      this.shadowRoot.querySelector(".refresh-btn")?.addEventListener("click", (e) => {
        e.stopPropagation();
        this.loadModels(true);
      });

      this.shadowRoot.querySelectorAll(".item[data-rt]").forEach((el) => {
        el.addEventListener("click", (e) => {
          if (e.target.closest("button[data-pick-lvl]")) return;
          this.select(el.dataset.rt, el.dataset.model, el.dataset.defaultLvl || "");
        });
      });

      this.shadowRoot.querySelectorAll("button[data-pick-lvl]").forEach((btn) => {
        btn.addEventListener("click", (e) => {
          e.stopPropagation();
          this.select(btn.dataset.pickRt, btn.dataset.pickModel, btn.dataset.pickLvl);
        });
      });
    }
  }

  if (!customElements.get("agent-model-picker")) {
    customElements.define("agent-model-picker", AgentModelPicker);
  }
  global.AgentRuntimeClient = AgentRuntimeClient;
})(window);
