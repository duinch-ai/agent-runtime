import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const appJSPath = path.join(__dirname, "static", "app.js");
const indexHTMLPath = path.join(__dirname, "static", "index.html");

function camelCaseAttr(name) {
  return name.replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
}

function decodeEntities(str) {
  return str
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&amp;/g, "&");
}

function createFakeDOM(initialHTML) {
  const docListeners = new Map();
  const winListeners = new Map();

  class FakeClassList {
    constructor(el) {
      this.el = el;
      this.set = new Set();
    }
    syncFromAttr(val) {
      this.set = new Set(String(val || "").split(/\s+/).filter(Boolean));
    }
    _updateAttr() {
      this.el._attrs.class = Array.from(this.set).join(" ");
    }
    add(...cls) {
      for (const c of cls) if (c) this.set.add(c);
      this._updateAttr();
    }
    remove(...cls) {
      for (const c of cls) this.set.delete(c);
      this._updateAttr();
    }
    toggle(c, force) {
      const next = force !== undefined ? Boolean(force) : !this.set.has(c);
      if (next) this.set.add(c);
      else this.set.delete(c);
      this._updateAttr();
      return next;
    }
    contains(c) {
      return this.set.has(c);
    }
  }

  class FakeElement {
    constructor(tagName = "div") {
      this.tagName = tagName.toUpperCase();
      this.children = [];
      this.parentNode = null;
      this._attrs = {};
      this.dataset = {};
      this.style = {};
      this.classList = new FakeClassList(this);
      this._listeners = new Map();
      this._text = "";
      this._html = "";
      this.value = "";
      this.checked = false;
      this.disabled = false;
      this.open = false;
      this.scrollTop = 0;
      this.scrollHeight = 0;
      this.focused = false;
    }
    get id() {
      return this._attrs.id || "";
    }
    set id(v) {
      this._attrs.id = String(v);
    }
    get className() {
      return this._attrs.class || "";
    }
    set className(v) {
      this._attrs.class = String(v);
      this.classList.syncFromAttr(v);
    }
    get isConnected() {
      let cur = this;
      while (cur) {
        if (cur === rootEl) return true;
        cur = cur.parentNode;
      }
      return false;
    }
    setAttribute(name, val) {
      const s = String(val);
      this._attrs[name] = s;
      if (name === "class") this.classList.syncFromAttr(s);
      if (name === "value") this.value = s;
      if (name === "disabled") this.disabled = true;
      if (name === "checked") this.checked = true;
      if (name.startsWith("data-")) {
        this.dataset[camelCaseAttr(name.slice(5))] = s;
      }
    }
    getAttribute(name) {
      return Object.prototype.hasOwnProperty.call(this._attrs, name) ? this._attrs[name] : null;
    }
    removeAttribute(name) {
      delete this._attrs[name];
      if (name === "disabled") this.disabled = false;
      if (name === "checked") this.checked = false;
      if (name === "class") this.classList.syncFromAttr("");
    }
    appendChild(child) {
      child.parentNode = this;
      this.children.push(child);
      return child;
    }
    set innerHTML(html) {
      this._html = String(html || "");
      this._text = "";
      this.children = parseHTMLInto(this._html, this);
    }
    get innerHTML() {
      return this._html;
    }
    set textContent(t) {
      this._text = String(t ?? "");
      this.children = [];
    }
    get textContent() {
      if (this.children.length === 0) return this._text;
      return this._text + this.children.map((c) => c.textContent).join("");
    }
    focus() {
      this.focused = true;
    }
    addEventListener(type, fn) {
      if (!this._listeners.has(type)) this._listeners.set(type, []);
      this._listeners.get(type).push(fn);
    }
    dispatchEvent(ev) {
      ev.target ??= this;
      ev.currentTarget = this;
      ev.preventDefault ??= () => { ev.defaultPrevented = true; };
      ev.stopPropagation ??= () => { ev.propagationStopped = true; };
      for (const fn of this._listeners.get(ev.type) || []) {
        fn(ev);
      }
      if (!ev.propagationStopped && this.parentNode) {
        this.parentNode.dispatchEvent({ ...ev, currentTarget: this.parentNode });
      }
    }
    click() {
      this.dispatchEvent({ type: "click", target: this });
    }
    requestSubmit() {
      this.dispatchEvent({ type: "submit", target: this });
    }
    matches(selector) {
      return matchSimpleSelector(this, selector);
    }
    closest(selector) {
      let cur = this;
      while (cur) {
        if (cur.matches && cur.matches(selector)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
    querySelectorAll(selector) {
      const out = [];
      const walk = (node) => {
        for (const ch of node.children) {
          if (matchSelectorChain(ch, selector)) out.push(ch);
          walk(ch);
        }
      };
      walk(this);
      return out;
    }
    querySelector(selector) {
      return this.querySelectorAll(selector)[0] || null;
    }
    getBoundingClientRect() {
      return { top: 0, left: 0, right: 100, bottom: 30, width: 100, height: 30 };
    }
  }

  function matchSimpleSelector(el, sel) {
    if (!el || !el.tagName) return false;
    let rest = sel.trim();
    if (!rest) return false;
    const tagMatch = rest.match(/^[a-zA-Z0-9_-]+/);
    if (tagMatch) {
      if (el.tagName !== tagMatch[0].toUpperCase()) return false;
      rest = rest.slice(tagMatch[0].length);
    }
    while (rest.length > 0) {
      if (rest[0] === "#") {
        const m = rest.slice(1).match(/^[a-zA-Z0-9_-]+/);
        if (!m || el.id !== m[0]) return false;
        rest = rest.slice(1 + m[0].length);
      } else if (rest[0] === ".") {
        const m = rest.slice(1).match(/^[a-zA-Z0-9_-]+/);
        if (!m || !el.classList.contains(m[0])) return false;
        rest = rest.slice(1 + m[0].length);
      } else if (rest[0] === "[") {
        const end = rest.indexOf("]");
        if (end < 0) return false;
        const inner = rest.slice(1, end);
        const eq = inner.indexOf("=");
        if (eq >= 0) {
          const k = inner.slice(0, eq).trim();
          const v = inner.slice(eq + 1).trim().replace(/^["']|["']$/g, "");
          if (el.getAttribute(k) !== v) return false;
        } else {
          if (el.getAttribute(inner.trim()) === null) return false;
        }
        rest = rest.slice(end + 1);
      } else {
        return false;
      }
    }
    return true;
  }

  function matchSelectorChain(el, selector) {
    const parts = selector.trim().split(/\s+/).filter(Boolean);
    if (parts.length === 0) return false;
    if (!matchSimpleSelector(el, parts[parts.length - 1])) return false;
    let cur = el.parentNode;
    for (let i = parts.length - 2; i >= 0; i--) {
      while (cur && !matchSimpleSelector(cur, parts[i])) {
        cur = cur.parentNode;
      }
      if (!cur) return false;
      cur = cur.parentNode;
    }
    return true;
  }

  const voidTags = new Set(["input", "img", "br", "hr", "meta", "link", "circle", "path", "rect", "line", "polyline", "stop"]);

  function parseHTMLInto(html, parent) {
    parent.children = [];
    const stack = [parent];
    const tokenRe = /<!--[\s\S]*?-->|<\/([a-zA-Z0-9-]+)\s*>|<([a-zA-Z0-9-]+)([^>]*?)(\/?)>|([^<]+)/g;
    let m;
    while ((m = tokenRe.exec(html)) !== null) {
      if (m[1]) {
        const closeTag = m[1].toUpperCase();
        while (stack.length > 1) {
          const top = stack.pop();
          if (top.tagName === closeTag) break;
        }
      } else if (m[2]) {
        const tag = m[2].toLowerCase();
        const attrStr = m[3] || "";
        const selfClose = Boolean(m[4]) || voidTags.has(tag);
        const el = new FakeElement(tag);
        const attrRe = /([a-zA-Z0-9_:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?/g;
        let am;
        while ((am = attrRe.exec(attrStr)) !== null) {
          const val = am[2] ?? am[3] ?? am[4] ?? "";
          el.setAttribute(am[1], decodeEntities(val));
        }
        stack[stack.length - 1].appendChild(el);
        if (!selfClose) stack.push(el);
      } else if (m[5]) {
        const top = stack[stack.length - 1];
        top._text += decodeEntities(m[5]);
      }
    }
    return parent.children;
  }

  const rootEl = new FakeElement("html");
  const bodyEl = new FakeElement("body");
  rootEl.appendChild(bodyEl);
  const bodyMatch = initialHTML.match(/<body[^>]*>([\s\S]*)<\/body>/i);
  bodyEl.innerHTML = bodyMatch ? bodyMatch[1] : initialHTML;

  const documentObj = {
    body: bodyEl,
    hidden: false,
    title: "Agent Runtime",
    getElementById(id) {
      return bodyEl.querySelector(`#${id}`);
    },
    querySelector(sel) {
      return bodyEl.querySelector(sel);
    },
    querySelectorAll(sel) {
      return bodyEl.querySelectorAll(sel);
    },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of docListeners.get(ev.type) || []) fn(ev);
    },
  };

  return { document: documentObj, winListeners };
}

function createFakeTimers() {
  let now = 1000;
  let nextID = 1;
  const timers = new Map();

  return {
    now: () => now,
    setTimeout(fn, ms = 0) {
      const id = nextID++;
      timers.set(id, { fn, at: now + Math.max(0, ms), interval: null });
      return id;
    },
    clearTimeout(id) {
      timers.delete(id);
    },
    setInterval(fn, ms = 0) {
      const id = nextID++;
      const step = Math.max(1, ms);
      timers.set(id, { fn, at: now + step, interval: step });
      return id;
    },
    clearInterval(id) {
      timers.delete(id);
    },
    async advanceBy(ms) {
      const target = now + ms;
      while (true) {
        let earliest = null;
        for (const [id, t] of timers.entries()) {
          if (t.at <= target && (!earliest || t.at < earliest.t.at)) {
            earliest = { id, t };
          }
        }
        if (!earliest) break;
        now = earliest.t.at;
        if (earliest.t.interval !== null) {
          earliest.t.at = now + earliest.t.interval;
        } else {
          timers.delete(earliest.id);
        }
        earliest.t.fn();
        await Promise.resolve();
        await Promise.resolve();
      }
      now = target;
    },
  };
}

function sseResponse(frames) {
  const text = frames.map(([ev, data]) => `event: ${ev}\ndata: ${JSON.stringify(data)}\n\n`).join("");
  const bytes = new TextEncoder().encode(text);
  let sent = false;
  return {
    ok: true,
    status: 200,
    body: {
      getReader() {
        return {
          async read() {
            if (sent) return { done: true, value: undefined };
            sent = true;
            return { done: false, value: bytes };
          },
        };
      },
    },
  };
}

async function flushMicrotasks(rounds = 8) {
  for (let i = 0; i < rounds; i++) {
    await new Promise((r) => setImmediate(r));
  }
}

function setupApp({ windowOpenResult = {}, initialDelayProfilesRefresh = null } = {}) {
  const html = fs.readFileSync(indexHTMLPath, "utf8");
  const js = fs.readFileSync(appJSPath, "utf8");
  const { document, winListeners } = createFakeDOM(html);
  const fakeTimers = createFakeTimers();

  const runtimeData = {
    id: "antigravity-cli",
    name: "Antigravity",
    enabled: true,
    installed: true,
    cliCommand: "agy",
    loginCommand: "agy login",
    effectiveLoginCommand: "agy login",
    auth: { status: "signed-in", account: "one@gmail.com", billing: "subscription" },
    profiles: [
      { id: "p1", runtime: "antigravity-cli", account: "one@gmail.com", authStatus: "signed-in", hasSnapshot: true, active: true },
    ],
    supportsVault: true,
  };

  const calls = {
    loginPosts: [],
    openUrls: [],
    windowOpens: [],
    createdProfiles: [],
    deletedProfiles: [],
  };

  let profilesRefreshControl = null;

  const fetchMock = async (url, opts = {}) => {
    const method = (opts.method || "GET").toUpperCase();
    if (url.startsWith("./api/runtimes/stream")) {
      return sseResponse([
        ["meta", { order: ["antigravity-cli"], host: { allowToggle: false } }],
        ["runtime", runtimeData],
      ]);
    }
    if (url === "./api/auth/status") {
      return { ok: true, status: 200, json: async () => ({ passwordEnabled: false, totpEnabled: false, canLogout: false }) };
    }
    if (url === "./api/tunnel") {
      return { ok: true, status: 200, json: async () => ({ running: false, installed: true }) };
    }
    if (url.startsWith("./api/runtimes/antigravity-cli/models")) {
      return { ok: true, status: 200, json: async () => ({ models: [] }) };
    }
    if (url.startsWith("./api/runtimes/antigravity-cli/profiles") && method === "GET") {
      if (initialDelayProfilesRefresh && url.includes("refresh=1")) {
        await new Promise((resolve) => {
          profilesRefreshControl = resolve;
        });
      }
      return {
        ok: true,
        status: 200,
        json: async () => ({
          activeProfileId: "p1",
          profiles: runtimeData.profiles,
        }),
      };
    }
    if (url.startsWith("./api/login-history")) {
      return { ok: true, status: 200, json: async () => ({ history: [] }) };
    }
    if (url === "./api/runtimes/antigravity-cli/profiles" && method === "POST") {
      const id = `new-prof-${calls.createdProfiles.length + 1}`;
      calls.createdProfiles.push(id);
      return {
        ok: true,
        status: 201,
        json: async () => ({ profile: { id, runtime: "antigravity-cli" } }),
      };
    }
    if (url.startsWith("./api/runtimes/antigravity-cli/profiles/") && method === "DELETE") {
      calls.deletedProfiles.push(url);
      return { ok: true, status: 200, json: async () => ({ removed: true }) };
    }
    if (url === "./api/runtimes/antigravity-cli/login" && method === "POST") {
      const body = JSON.parse(opts.body || "{}");
      calls.loginPosts.push({ url, body, aborted: Boolean(opts.signal?.aborted) });
      return sseResponse([
        ["started", { loginId: "login-123" }],
        ["url", { url: "https://accounts.google.com/o/oauth2/auth?state=test-abc" }],
      ]);
    }
    if (url === "./api/open-url" && method === "POST") {
      const body = JSON.parse(opts.body || "{}");
      calls.openUrls.push(body.url);
      return { ok: true, status: 200, json: async () => ({ opened: true }) };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  const sandbox = {
    console,
    URLSearchParams,
    Map,
    Set,
    Array,
    Object,
    JSON,
    Math,
    Promise,
    Error,
    TextDecoder,
    AbortController,
    encodeURIComponent,
    decodeURIComponent,
    Date: { now: fakeTimers.now },
    setTimeout: fakeTimers.setTimeout,
    clearTimeout: fakeTimers.clearTimeout,
    setInterval: fakeTimers.setInterval,
    clearInterval: fakeTimers.clearInterval,
    fetch: fetchMock,
    localStorage: {
      _map: new Map(),
      getItem(k) { return this._map.get(k) ?? null; },
      setItem(k, v) { this._map.set(k, String(v)); },
    },
    history: { replaceState() {} },
    navigator: { language: "en-US", clipboard: { writeText: async () => {}, readText: async () => "" } },
    document,
    window: null,
  };

  const windowObj = {
    location: { search: "", hash: "", pathname: "/", href: "http://127.0.0.1:4317/" },
    innerHeight: 800,
    matchMedia: () => ({ matches: true, addEventListener() {} }),
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    scrollTo() {},
    confirm: () => true,
    open(u, target, features) {
      calls.windowOpens.push({ url: u, target, features });
      return windowOpenResult;
    },
  };
  sandbox.window = windowObj;
  sandbox.globalThis = sandbox;

  vm.runInNewContext(js, sandbox, { filename: appJSPath });

  return {
    document,
    fakeTimers,
    calls,
    resolveProfilesRefresh: () => profilesRefreshControl && profilesRefreshControl(),
  };
}

test("countdown completes even when background renderDetail runs mid-countdown and opens URL once", async () => {
  const { document, fakeTimers, calls, resolveProfilesRefresh } = setupApp({
    windowOpenResult: null, // Simulate WKWebView where window.open returns null
    initialDelayProfilesRefresh: true,
  });
  await flushMicrotasks();

  const addBtn = document.getElementById("toggle-add-profile-btn");
  assert.ok(addBtn, "expected add-account button");
  addBtn.click();
  await flushMicrotasks();

  const modal = document.getElementById("add-account-modal");
  assert.ok(modal, "expected add-account-modal to be open");
  assert.equal(calls.loginPosts.length, 0, "must not start login before countdown ends");

  // Simulate background loadProfilesAndHistory finishing during the 2s countdown and calling renderDetail()
  await fakeTimers.advanceBy(600);
  resolveProfilesRefresh();
  await flushMicrotasks();

  assert.equal(calls.loginPosts.length, 0, "still must not start login before 2s completes");

  // Finish countdown (past 2000ms)
  await fakeTimers.advanceBy(1600);
  await flushMicrotasks();

  assert.equal(calls.loginPosts.length, 1, "must trigger login exactly once after countdown");
  const urlBar = document.getElementById("login-url-bar");
  assert.ok(urlBar && !urlBar.classList.contains("hidden"), "expected login URL bar to remain visible in modal");
  const verifyStep = document.getElementById("login-step-verify");
  assert.ok(verifyStep && !verifyStep.classList.contains("hidden"), "expected verify step to be visible in modal");

  // Clicking Open button in WKWebView (window.open returns null) uses /api/open-url fallback once
  const openBtn = document.querySelector(".login-open-btn");
  assert.ok(openBtn, "expected Open button");
  openBtn.click();
  await flushMicrotasks();
  assert.deepEqual(calls.openUrls, ["https://accounts.google.com/o/oauth2/auth?state=test-abc"]);
});

test("cancelling popup during countdown prevents starting login or opening browser", async () => {
  const { document, fakeTimers, calls } = setupApp();
  await flushMicrotasks();

  document.getElementById("toggle-add-profile-btn").click();
  await flushMicrotasks();

  assert.ok(document.getElementById("add-account-modal"), "modal should be open");

  // Cancel after 600ms (before 2000ms countdown finishes)
  await fakeTimers.advanceBy(600);
  document.getElementById("stop-login-btn").click();
  await flushMicrotasks();

  assert.equal(document.getElementById("add-account-modal"), null, "modal should close on cancel");

  // Advance well past countdown duration
  await fakeTimers.advanceBy(5000);
  await flushMicrotasks();

  assert.equal(calls.loginPosts.length, 0, "cancelled countdown must never call /login");
  assert.equal(calls.openUrls.length, 0, "cancelled countdown must never open URL");
  assert.equal(calls.deletedProfiles.length, 1, "cancelled add should clean up temporary profile");
});

test("double-clicking add-account button does not open duplicate login or duplicate browser", async () => {
  const { document, fakeTimers, calls } = setupApp();
  await flushMicrotasks();

  const addBtn = document.getElementById("toggle-add-profile-btn");
  addBtn.click();
  await flushMicrotasks();
  addBtn.click();
  await flushMicrotasks();

  await fakeTimers.advanceBy(2500);
  await flushMicrotasks();

  assert.equal(calls.createdProfiles.length, 1, "double click must only create one pending profile");
  assert.equal(calls.loginPosts.length, 1, "double click must only trigger one login request");

  // Clicking Open in a regular browser (window.open returns truthy) opens once and does NOT call /api/open-url
  const openBtn = document.querySelector(".login-open-btn");
  assert.ok(openBtn, "expected Open button");
  openBtn.click();
  await flushMicrotasks();
  assert.equal(calls.windowOpens.length, 1, "regular browser should call window.open once");
  assert.equal(calls.openUrls.length, 0, "regular browser must not duplicate via /api/open-url");
});

test("pressing Escape during countdown cancels modal and prevents opening browser", async () => {
  const { document, fakeTimers, calls } = setupApp();
  await flushMicrotasks();

  document.getElementById("toggle-add-profile-btn").click();
  await flushMicrotasks();
  assert.ok(document.getElementById("add-account-modal"), "modal should be open");

  await fakeTimers.advanceBy(800);
  document.dispatchEvent({ type: "keydown", key: "Escape" });
  await flushMicrotasks();

  assert.equal(document.getElementById("add-account-modal"), null, "Escape should close modal");
  await fakeTimers.advanceBy(4000);
  await flushMicrotasks();

  assert.equal(calls.loginPosts.length, 0, "Escape cancel must never call /login");
  assert.equal(calls.openUrls.length, 0, "Escape cancel must never open URL");
});
