"use strict";
const el = (id) => document.getElementById(id);
const pageSize = 50;
const states = {
  ready: "待删除",
  deleted: "已删除",
  absent: "已不存在",
  changed: "已跳过",
  failed: "失败",
  cancelled: "未执行",
  unknown: "待核查",
};
let repositories = [],
  repository = "",
  tags = [],
  page = 0,
  generation = 0;
let selected = new Set(),
  preview = null,
  job = null,
  mode = "",
  timer,
  busy = false;
const show = (id, visible) => {
  el(id).hidden = !visible;
};
function notice(message = "") {
  el("notice").textContent = message;
  show("notice", Boolean(message));
}
function bind(id, event, action) {
  el(id).addEventListener(event, async (e) => {
    try {
      await action(e);
    } catch (err) {
      notice(err.message);
      if (el("dialog").open) el("dialogInfo").textContent = err.message;
    }
  });
}
async function api(path, body, signal) {
  const options =
    body === undefined
      ? {}
      : {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            "X-Regman-Request": "1",
          },
          body: JSON.stringify(body),
        };
  const response = await fetch("/api/" + path, { ...options, signal });
  if (response.status === 401) enterLogin();
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || "请求失败");
  return data;
}
function enterLogin() {
  resetMetadata();
  generation++;
  clearTimeout(timer);
  job = preview = null;
  repositories = [];
  tags = [];
  selected.clear();
  page = 0;
  mode = "";
  for (const id of [
    "repos",
    "tags",
    "details",
    "dialogInfo",
    "repoTitle",
    "selection",
    "pageInfo",
  ]) {
    el(id).replaceChildren();
  }
  show("showJob", false);
  repository = "";
  busy = false;
  el("dialog").close();
  show("workspace", false);
  show("logout", false);
  show("login", true);
}
function listPath(repo, last) {
  return "list?" + new URLSearchParams({ repo, last });
}
async function openWorkspace(preferred = "") {
  show("login", false);
  show("logout", true);
  show("workspace", true);
  const rev = ++generation;
  metadataRequest?.abort();
  const names = await listNames("", rev);
  if (rev !== generation) return;
  repositories = names;
  el("repoFilter").value = "";
  await chooseRepo(names.includes(preferred) ? preferred : names[0] || "");
  await pollJob();
}
function node(tag, text, className) {
  const n = document.createElement(tag);
  if (text !== undefined) n.textContent = text;
  if (className) n.className = className;
  return n;
}
function renderRepos() {
  const nav = el("repos");
  nav.replaceChildren();
  el("repoCount").textContent = repositories.length;
  for (const name of repositories.filter((x) =>
    x.includes(el("repoFilter").value),
  )) {
    const b = node("button", name);
    b.setAttribute("aria-current", String(repository === name));
    b.onclick = () => chooseRepo(name).catch((err) => notice(err.message));
    nav.append(b);
  }
  if (!nav.children.length) nav.append(node("small", "没有匹配的仓库"));
}
async function chooseRepo(name) {
  resetMetadata();
  const rev = ++generation;
  repository = name;
  selected.clear();
  tags = [];
  page = 0;
  busy = true;
  el("filter").value = "";
  el("repoTitle").textContent = name || "暂无仓库";
  notice();
  renderRepos();
  renderTags();
  try {
    if (name) {
      const names = await listNames(name, rev);
      if (rev !== generation) return;
      metadataRequest = new AbortController();
      await loadMetadata(name, names, metadataRequest.signal);
      if (rev !== generation) return;
      tags = names.sort(compareTags);
    }
  } finally {
    if (rev === generation) {
      busy = false;
      renderTags();
    }
  }
}
async function listNames(repo, rev) {
  const names = new Set();
  let last = "";
  do {
    const data = await api(listPath(repo, last));
    if (rev !== generation) return [];
    for (const name of data.items) names.add(name);
    last = data.next;
  } while (last);
  return [...names];
}

function compareTags(a, b) {
  if (a === b) return 0;
  if (a === "latest") return -1;
  if (b === "latest") return 1;
  const left = metadataCache.get(a).timestamp;
  const right = metadataCache.get(b).timestamp;
  // Preserve registry order when times match, including two unknown dates.
  return left === right ? 0 : right > left ? 1 : -1;
}
const filtered = () =>
  tags.filter((t) =>
    t.toLowerCase().includes(el("filter").value.toLowerCase()),
  );
const dateFormat = new Intl.DateTimeFormat("zh-CN", {
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});
const metadataCache = new Map();
let metadataRequest;

function resetMetadata() {
  metadataRequest?.abort();
  metadataCache.clear();
}

function displayMetadata({ date: cell, platforms }, info) {
  platforms.textContent =
    info.platforms?.join(" · ") || (info.error ? "" : "平台未知");
  cell.replaceChildren();
  if (!info.created) {
    cell.textContent = info.error ? "读取失败" : "未知";
    cell.title = info.error || "镜像未提供创建时间";
    return;
  }
  const time = node("time", dateFormat.format(new Date(info.created)));
  time.dateTime = info.created;
  time.title = info.created;
  cell.append(time);
}

// Read every tag before paginating so SHA tags on later registry pages can rank first.
async function loadMetadata(repo, names, signal) {
  let next = 0;
  const updateProgress = () => {
    el("pageInfo").textContent =
      `正在读取镜像创建时间 · ${metadataCache.size} / ${names.length}`;
  };
  updateProgress();
  async function worker() {
    while (!signal.aborted && next < names.length) {
      const tag = names[next++];
      let info;
      try {
        info = await api(
          "metadata?" + new URLSearchParams({ repo, tag }),
          undefined,
          signal,
        );
      } catch (error) {
        info = { error: error.message };
      }
      if (signal.aborted) return;
      const timestamp = Date.parse(info.created);
      info.timestamp = Number.isFinite(timestamp) ? timestamp : -Infinity;
      metadataCache.set(tag, info);
      updateProgress();
    }
  }
  await Promise.all([worker(), worker(), worker()]);
}

function renderTags() {
  const matches = filtered();
  const rows = matches.slice(page * pageSize, (page + 1) * pageSize);
  const list = el("tags");
  list.replaceChildren();
  for (const tag of rows) {
    const row = node("tr"),
      cell = node("td"),
      box = node("input");
    box.type = "checkbox";
    box.checked = selected.has(tag);
    box.setAttribute("aria-label", "选择 " + tag);
    box.onchange = () => {
      if (box.checked) selected.add(tag);
      else selected.delete(tag);
      renderTags();
    };
    cell.append(box);
    const name = node("td", tag, "tag");
    const platforms = node("small", "", "tag-note");
    name.append(platforms);
    row.append(cell, name);
    const date = node("td", undefined, "created");
    displayMetadata({ date, platforms }, metadataCache.get(tag));
    row.append(date);
    const end = node("td", undefined, "end"),
      b = node("button", "详情", "text");
    b.onclick = () => lookup(tag).catch((err) => notice(err.message));
    end.append(b);
    row.append(end);
    list.append(row);
  }
  if (!rows.length) {
    const td = node("td", busy ? "正在读取标签…" : "没有匹配的标签");
    td.colSpan = 4;
    const tr = node("tr");
    tr.append(td);
    list.append(tr);
  }
  const visible = rows.filter((t) => selected.has(t)).length;
  el("selectPage").checked = rows.length > 0 && visible === rows.length;
  el("selectPage").indeterminate = visible > 0 && visible < rows.length;
  el("selectPage").disabled = !rows.length || busy;
  el("prev").disabled = busy || !page;
  el("next").disabled = busy || (page + 1) * pageSize >= matches.length;
  const outside = selected.size - matches.filter((t) => selected.has(t)).length;
  el("selection").textContent =
    "已选 " +
    selected.size +
    " 项" +
    (outside ? "（筛选外 " + outside + " 项）" : "") +
    (selected.size > 500 ? " · 每批最多 500 项" : "");
  el("clear").disabled = !selected.size;
  el("selectMatches").disabled = busy || !matches.length;
  el("preview").disabled =
    busy || !selected.size || selected.size > 500 || (job && !job.done);
  el("pageInfo").textContent =
    "第 " + (page + 1) + " 页 · 共 " + tags.length + " 个标签";
}
function selectMatches() {
  const combined = new Set([...selected, ...filtered()]);
  if (combined.size > 500)
    throw new Error("每批最多 500 个标签，请缩小筛选范围");
  selected = combined;
  renderTags();
}
function modal(kind, title, info) {
  mode = kind;
  el("dialogTitle").textContent = title;
  el("dialogInfo").textContent = info;
  el("details").replaceChildren();
  for (const key of ["retry", "cancelJob", "confirm"]) show(key, false);
  if (!el("dialog").open) el("dialog").showModal();
}
async function lookup(tag) {
  const rev = generation;
  const digest = await api(
    "digest?" + new URLSearchParams({ repo: repository, tag }),
  );
  if (rev !== generation) return;
  modal("detail", "标签详情", repository + ":" + tag);
  el("details").append(node("code", digest));
}
function renderItems(items) {
  el("details").replaceChildren();
  for (const it of items) {
    const row = node("div", undefined, "result");
    row.append(node("code", it.tag), node("span", states[it.state]));
    if (it.digest) row.append(node("small", it.digest));
    if (it.message) row.append(node("small", it.message));
    el("details").append(row);
  }
}
async function prepare(repo, names) {
  const rev = generation;
  modal("loading", "正在生成预览", repo + " · " + names.length + " 项");
  const data = await api("preview", { repo, tags: names });
  if (rev !== generation || mode !== "loading" || !el("dialog").open) return;
  preview = data;
  const ready = data.items.filter((x) => x.state === "ready").length;
  modal(
    "preview",
    "预览删除",
    repo + " · 可删除 " + ready + " / " + names.length + " 个标签",
  );
  renderItems(data.items);
  el("confirm").textContent = "确认删除 " + ready + " 个标签";
  show("confirm", ready > 0);
}
function renderJob() {
  const remaining = job.items.filter((it) => it.state === "ready").length;
  modal(
    "job",
    job.done ? "批量删除结果" : "正在删除标签",
    job.repo +
      " · 已处理 " +
      (job.items.length - remaining) +
      " / " +
      job.items.length,
  );
  renderItems(job.items);
  show("cancelJob", !job.done);
  show("retry", job.done && retryItems().length > 0);
}
const retryItems = () =>
  job.items
    .filter((it) =>
      ["failed", "changed", "unknown", "cancelled"].includes(it.state),
    )
    .map((it) => it.tag);
async function pollJob() {
  clearTimeout(timer);
  const previous = job;
  job = await api("job");
  show("showJob", Boolean(job));
  renderTags();
  if (!job) return;
  if (mode === "job" && el("dialog").open) renderJob();
  if (!job.done)
    timer = setTimeout(
      () => pollJob().catch((err) => notice(err.message)),
      600,
    );
  else if (previous && !previous.done && job.repo === repository)
    await chooseRepo(repository);
}
bind("credentials", "submit", async (e) => {
  e.preventDefault();
  const form = e.target,
    btn = form.querySelector("button");
  btn.disabled = true;
  notice();
  try {
    await api("login", Object.fromEntries(new FormData(form)));
    form.reset();
    await openWorkspace();
  } finally {
    btn.disabled = false;
  }
});
bind("logout", "click", async () => {
  await api("logout", {});
  enterLogin();
  notice();
});
bind("refresh", "click", () => openWorkspace(repository));
bind("repoFilter", "input", renderRepos);
bind("filter", "input", () => {
  page = 0;
  renderTags();
});
bind("prev", "click", () => {
  page--;
  renderTags();
});
bind("next", "click", () => {
  page++;
  renderTags();
});
bind("clear", "click", () => {
  selected.clear();
  renderTags();
});
bind("selectPage", "change", () => {
  for (const t of filtered().slice(page * pageSize, (page + 1) * pageSize)) {
    if (el("selectPage").checked) selected.add(t);
    else selected.delete(t);
  }
  renderTags();
});
bind("selectMatches", "click", selectMatches);
bind("preview", "click", () => prepare(repository, [...selected]));
bind("confirm", "click", async () => {
  el("confirm").disabled = true;
  try {
    job = await api("delete", { id: preview.id });
    renderJob();
    show("showJob", true);
    selected.clear();
    renderTags();
    if (job.done && repository === job.repo) await chooseRepo(repository);
    await pollJob();
  } finally {
    el("confirm").disabled = false;
  }
});
bind("showJob", "click", async () => {
  await pollJob();
  if (job) renderJob();
});
bind("retry", "click", () => prepare(job.repo, retryItems()));
bind("cancelJob", "click", async () => {
  await api("cancel", { id: job.id });
  await pollJob();
});
bind("close", "click", () => el("dialog").close());
bind("dialog", "close", () => {
  mode = "";
});
async function init() {
  const token = new URLSearchParams(location.hash.slice(1)).get("login");
  if (token !== null)
    history.replaceState(null, "", location.pathname + location.search);
  const session = await api("session");
  el("endpoint").textContent = session.registry;
  el("loginHost").textContent = session.registry;
  show("credentials", !session.local);
  show("localLogin", session.local);
  if (session.local && token !== null) {
    try {
      await api("local-login", { token });
    } catch (error) {
      if (!session.authenticated) {
        enterLogin();
        notice(error.message);
        return;
      }
    }
    await openWorkspace();
  } else if (session.authenticated) await openWorkspace();
  else enterLogin();
}
function initialize() {
  init().catch((err) => notice(err.message));
}
window.addEventListener("hashchange", initialize);
initialize();
