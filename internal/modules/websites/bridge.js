// The preview bridge runs inside a website preview, which WeManageIt shows
// in a sandboxed frame. It reports the page's scroll position, its
// data-wmi-field regions and a snapshot of its visible text to the editor,
// and draws the outlines the editor asks for. It never reads cookies or
// storage (the sandbox has none) and renders every value as text.
(() => {
  "use strict";
  const PARENT = __WMI_PARENT__;
  if (window.parent === window) return;
  const FIELD = "data-wmi-field";
  const post = (message) => {
    try {
      window.parent.postMessage(Object.assign({ wmi: 1 }, message), PARENT);
    } catch (e) {
      // The editor went away; nothing to report to.
    }
  };
  const clip = (s, n) => String(s == null ? "" : s).slice(0, n);
  const path = () => location.pathname + location.search;
  const maxScroll = () =>
    Math.max(0, document.documentElement.scrollHeight - window.innerHeight);

  function regions() {
    const out = [];
    for (const el of document.querySelectorAll("[" + FIELD + "]")) {
      if (out.length >= 2000) break;
      const r = el.getBoundingClientRect();
      if (!r.width && !r.height) continue;
      out.push({
        field: clip(el.getAttribute(FIELD), 300),
        x: Math.round(r.left + window.scrollX),
        y: Math.round(r.top + window.scrollY),
        w: Math.round(r.width),
        h: Math.round(r.height),
        text: clip((el.innerText || "").trim().replace(/\s+/g, " "), 200),
      });
    }
    return out;
  }

  // snapshot is what a visitor sees: the lines of visible text, images by
  // their alt text and address, and links by their text and address.
  // Content-hashed file names are reduced so rebuilding alone differs not.
  const unhash = (u) => {
    try {
      const url = new URL(u, location.href);
      const p = url.pathname.replace(/[-.][A-Za-z0-9_]{8,}(?=\.[a-z0-9]+$)/i, "");
      return url.origin === location.origin ? p : url.origin + p;
    } catch (e) {
      return clip(u, 300);
    }
  };
  function snapshot() {
    const ignored = (el) => el.closest && el.closest("[data-wmi-ignore]");
    const lines = (el) =>
      (el.innerText || "")
        .split("\n")
        .map((l) => l.replace(/\s+/g, " ").trim())
        .filter(Boolean);
    // Lines inside data-wmi-ignore regions are taken out once each.
    const skip = new Map();
    for (const el of document.querySelectorAll("[data-wmi-ignore]"))
      for (const l of lines(el)) skip.set(l, (skip.get(l) || 0) + 1);
    const text = (document.body ? lines(document.body) : [])
      .filter((l) => {
        const n = skip.get(l) || 0;
        if (n) skip.set(l, n - 1);
        return !n;
      })
      .slice(0, 5000)
      .map((l) => clip(l, 500));
    const images = [];
    for (const img of document.images) {
      if (images.length >= 1000 || ignored(img)) continue;
      images.push(clip(img.alt, 200) + " · " + unhash(img.currentSrc || img.src));
    }
    const links = [];
    for (const a of document.links) {
      if (links.length >= 1000 || ignored(a)) continue;
      links.push(clip((a.innerText || "").trim().replace(/\s+/g, " "), 200) + " → " + unhash(a.href));
    }
    return { text, images, links, title: clip(document.title, 200) };
  }

  // Outlines: the editor names fields; each is drawn on the regions marked
  // with that field or, failing that, with the nearest field containing it.
  let items = [];
  let layer = null;
  function host() {
    if (layer) return layer;
    const el = document.createElement("wmi-preview-outlines");
    el.style.cssText = "position:absolute;top:0;left:0;width:0;height:0;z-index:2147483647;pointer-events:none;";
    const root = el.attachShadow({ mode: "closed" });
    const style = document.createElement("style");
    style.textContent =
      ".box{position:absolute;box-sizing:border-box;border:2px solid #00cbea;border-radius:4px}" +
      ".box.live{border-style:dashed}" +
      ".box.focus{border-width:3px;box-shadow:0 0 0 3px rgba(0,203,234,.25)}" +
      ".tag{position:absolute;left:-2px;bottom:100%;max-width:min(32rem,90vw);margin-bottom:2px;padding:2px 6px;border-radius:4px;" +
      "background:#07181d;color:#f3f5f7;font:600 12px/1.4 system-ui,sans-serif;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}" +
      ".box.below .tag{bottom:auto;top:100%;margin:2px 0 0}";
    root.appendChild(style);
    const boxes = document.createElement("div");
    root.appendChild(boxes);
    document.documentElement.appendChild(el);
    layer = boxes;
    return layer;
  }
  function targets(field) {
    const all = Array.from(document.querySelectorAll("[" + FIELD + "]"));
    const exact = all.filter((el) => el.getAttribute(FIELD) === field);
    if (exact.length) return exact;
    let best = [];
    let length = 0;
    for (const el of all) {
      const f = el.getAttribute(FIELD) || "";
      if (field.startsWith(f + "/") && f.length >= length) {
        if (f.length > length) best = [];
        length = f.length;
        best.push(el);
      }
    }
    return best;
  }
  function draw() {
    if (!items.length && !layer) return;
    const boxes = host();
    boxes.textContent = "";
    const found = [];
    for (const item of items) {
      const els = targets(item.field);
      if (els.length) found.push(item.field);
      for (const el of els) {
        const r = el.getBoundingClientRect();
        if (!r.width && !r.height) continue;
        const box = document.createElement("div");
        box.className = "box" + (item.kind === "live" ? " live" : "") + (item.focus ? " focus" : "") + (r.top + window.scrollY < 24 ? " below" : "");
        box.style.left = r.left + window.scrollX - 3 + "px";
        box.style.top = r.top + window.scrollY - 3 + "px";
        box.style.width = r.width + 6 + "px";
        box.style.height = r.height + 6 + "px";
        if (item.label) {
          const tag = document.createElement("span");
          tag.className = "tag";
          tag.textContent = item.label;
          box.appendChild(tag);
        }
        boxes.appendChild(box);
      }
    }
    post({ type: "outlined", path: path(), found });
  }

  let lock = 0;
  let pending = false;
  window.addEventListener(
    "scroll",
    () => {
      if (pending || Date.now() < lock) return;
      pending = true;
      requestAnimationFrame(() => {
        pending = false;
        const max = maxScroll();
        post({ type: "scroll", f: max ? window.scrollY / max : 0, y: Math.round(window.scrollY) });
      });
    },
    { passive: true },
  );

  let picking = false;
  document.addEventListener(
    "click",
    (e) => {
      if (!picking) return;
      const el = e.target && e.target.closest && e.target.closest("[" + FIELD + "]");
      e.preventDefault();
      e.stopPropagation();
      post({ type: "pick", field: el ? clip(el.getAttribute(FIELD), 300) : "", path: path() });
    },
    true,
  );

  window.addEventListener("message", (e) => {
    if (e.source !== window.parent) return;
    const d = e.data;
    if (!d || d.wmi !== 1 || typeof d.type !== "string") return;
    switch (d.type) {
      case "scrollTo": {
        lock = Date.now() + 200;
        const f = Number(d.f);
        if (Number.isFinite(f)) window.scrollTo(0, Math.max(0, Math.min(1, f)) * maxScroll());
        break;
      }
      case "reveal": {
        const els = typeof d.field === "string" ? targets(d.field) : [];
        if (els[0]) els[0].scrollIntoView({ block: "center" });
        break;
      }
      case "outline":
        items = Array.isArray(d.items)
          ? d.items.slice(0, 500).filter((i) => i && typeof i.field === "string").map((i) => ({
              field: clip(i.field, 300),
              label: clip(i.label, 300),
              kind: i.kind === "live" ? "live" : "changed",
              focus: !!i.focus,
            }))
          : [];
        draw();
        break;
      case "pick":
        picking = !!d.on;
        document.documentElement.style.cursor = picking ? "crosshair" : "";
        break;
      case "snapshot":
        post(Object.assign({ type: "snapshot", id: clip(d.id, 64), path: path() }, snapshot()));
        break;
    }
  });

  // Report the page once it settles, and again when it changes: single-page
  // sites render and navigate without loading a new document.
  let timer = 0;
  const report = () => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      post({ type: "page", path: path(), title: clip(document.title, 200), regions: regions(), height: document.documentElement.scrollHeight });
      draw();
    }, 250);
  };
  for (const name of ["pushState", "replaceState"]) {
    const original = history[name];
    history[name] = function () {
      const r = original.apply(this, arguments);
      report();
      return r;
    };
  }
  window.addEventListener("popstate", report);
  window.addEventListener("resize", report);
  window.addEventListener("load", report);
  const start = () => {
    post({ type: "ready", path: path() });
    report();
    // The outline layer lives in a closed shadow root, so drawing it does
    // not count as a change of the page.
    const own = (n) => n.nodeName === "WMI-PREVIEW-OUTLINES";
    new MutationObserver((records) => {
      if (records.every((r) => [...r.addedNodes, ...r.removedNodes].length > 0 && [...r.addedNodes, ...r.removedNodes].every(own))) return;
      report();
    }).observe(document.documentElement, { childList: true, subtree: true, characterData: true });
  };
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", start);
  else start();
})();
