"use strict";
// Demo client for geo-velocity-guard. Same-origin fetches only; all text is
// inserted with textContent.
const COUNTRIES = [
  { code: "TW", name: "Taiwan", ip: "168.95.1.1" },
  { code: "JP", name: "Japan", ip: "202.12.27.33" },
  { code: "KR", name: "South Korea", ip: "168.126.63.1" },
  { code: "US", name: "United States", ip: "8.8.8.8" },
  { code: "AU", name: "Australia", ip: "1.1.1.1" },
  { code: "??", name: "Private IP", ip: "10.0.0.1" },
];
const $ = (id) => document.getElementById(id);
let threshold = 3;
let simulate = true;

function newUser() {
  const id = "demo-" + Math.random().toString(36).slice(2, 8);
  try { sessionStorage.setItem("gvg-user", id); } catch (_) { /* storage may be unavailable */ }
  return id;
}
let user = (() => { try { return sessionStorage.getItem("gvg-user"); } catch (_) { return null; } })() || newUser();

async function api(path, opts) {
  const res = await fetch(path, opts);
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(body.error || "HTTP " + res.status);
  return body;
}

function setStatus(list, countries) {
  $("status").dataset.list = list;
  $("list").textContent = list;
  const n = countries.length;
  const which = n ? ` (${countries.join(", ")})` : "";
  $("progress").textContent = `${n} ${n === 1 ? "country" : "countries"} in window${which} · triggers at ${threshold}`;
}

function banner(text, isError) {
  const b = $("banner");
  b.hidden = !text;
  b.textContent = text || "";
  b.classList.toggle("error", !!isError);
}

function addRow(kind, c, res) {
  $("empty").hidden = true;
  const li = document.createElement("li");
  const cells = [
    ["t", new Date().toLocaleTimeString("en-GB")],
    ["k", kind],
    ["", `${c.name} · ${res.country || "unknown country"}`],
    [res.graylisted_now ? "flag" : "", res.graylisted_now ? "→ GRAY" : res.list],
  ];
  for (const [cls, text] of cells) {
    const span = document.createElement("span");
    if (cls) span.className = cls;
    span.textContent = text;
    li.appendChild(span);
  }
  $("timeline").prepend(li);
}

async function act(c, button) {
  const kind = $("kind").value;
  document.querySelectorAll(".country").forEach((b) => (b.disabled = true));
  banner("");
  try {
    const res = await api("/v1/activities", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ user_id: user, kind, simulate_ip: c.ip }),
    });
    addRow(kind, c, res);
    setStatus(res.list, res.countries_in_window || []);
    if (res.graylisted_now) banner(`Moved to the gray list: ${res.countries_in_window.join(", ")} within the window.`);
    else if (res.list !== "NORMAL") banner(`Already on the ${res.list} list; no duplicate change is recorded.`);
  } catch (e) {
    banner("Request failed: " + e.message, true);
  } finally {
    document.querySelectorAll(".country").forEach((b) => (b.disabled = !simulate));
    button.focus();
  }
}

function renderCountries() {
  const wrap = $("countries");
  for (const c of COUNTRIES) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "country";
    const name = document.createElement("span");
    name.className = "name";
    name.textContent = c.name;
    const ip = document.createElement("span");
    ip.className = "ip";
    ip.textContent = c.ip;
    b.append(name, ip);
    b.addEventListener("click", () => act(c, b));
    wrap.appendChild(b);
  }
}

function reset() {
  user = newUser();
  $("user").textContent = user;
  $("timeline").replaceChildren();
  $("empty").hidden = false;
  banner("");
  setStatus("NORMAL", []);
}

async function init() {
  $("user").textContent = user;
  renderCountries();
  $("reset").addEventListener("click", reset);
  setStatus("NORMAL", []);
  try {
    const info = await api("/v1/whoami");
    threshold = info.rule.threshold;
    simulate = info.simulate_ip;
    $("threshold").textContent = threshold;
    $("window").textContent = info.rule.window_human;
    $("my-ip").textContent = info.ip;
    $("my-country").textContent = info.country || "unknown (not in demo geo table)";
    $("version").textContent = info.version;
    setStatus("NORMAL", []);
    if (!info.simulate_ip) {
      document.querySelectorAll(".country").forEach((b) => (b.disabled = true));
      banner("This deployment does not accept simulated IPs, so the buttons are disabled.", true);
    }
  } catch (e) {
    banner("Could not reach the service: " + e.message, true);
  }
  try {
    const st = await api(`/v1/users/${encodeURIComponent(user)}/status`);
    setStatus(st.status.list, []);
  } catch (_) { /* new user: 404 is expected */ }
}
init();
