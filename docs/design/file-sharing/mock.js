// Preview helpers: the shared app shell, tabs, dialogs, choice cards and the
// light/dark switch. Every action is simulated.
(function () {
  const root = document.documentElement;
  try {
    const t = localStorage.getItem("wmi-mock-theme");
    if (t) root.dataset.theme = t;
  } catch (e) {}

  const icon = (d) =>
    `<svg class="ico" viewBox="0 0 24 24" aria-hidden="true">${d}</svg>`;
  window.mockIcon = icon;
  const I = {
    share: '<path d="M4 20h16a1 1 0 0 0 1-1V8a1 1 0 0 0-1-1h-7l-2-3H4a1 1 0 0 0-1 1v14a1 1 0 0 0 1 1Z"/><path d="M12 11v6M9 14h6"/>',
    users: '<circle cx="9" cy="8" r="3.5"/><path d="M2.5 20a6.5 6.5 0 0 1 13 0"/><path d="M16 4.5a3.5 3.5 0 0 1 0 7M18 14.5a6.5 6.5 0 0 1 3.5 5.5"/>',
    link: '<path d="M10 14a4 4 0 0 0 5.66 0l3-3a4 4 0 0 0-5.66-5.66l-1 1"/><path d="M14 10a4 4 0 0 0-5.66 0l-3 3a4 4 0 0 0 5.66 5.66l1-1"/>',
    plug: '<path d="M9 2v6M15 2v6M6 8h12v4a6 6 0 0 1-12 0Z"/><path d="M12 18v4"/>',
    swap: '<path d="M7 4 3 8l4 4"/><path d="M3 8h14"/><path d="m17 20 4-4-4-4"/><path d="M21 16H7"/>',
    server: '<rect x="3" y="4" width="18" height="7" rx="1.5"/><rect x="3" y="13" width="18" height="7" rx="1.5"/><path d="M7 7.5h.01M7 16.5h.01"/>',
    activity: '<path d="M3 12h4l3 8 4-16 3 8h4"/>',
  };
  const nav = [
    ["Shares", "shares.html", I.share, "14"],
    ["Share Users", "share-users.html", I.users, "37"],
    ["Links", "share-detail.html#links", I.link, "22"],
    ["File Connections", "connections.html", I.plug, "6"],
    ["Transfer Jobs", "transfer-job.html", I.swap, "4"],
    ["Protocols", "protocols.html", I.server, ""],
    ["File Activity", "share-detail.html#activity", I.activity, ""],
  ];
  const shell = document.getElementById("shell");
  if (shell) {
    const page = shell.dataset.page;
    const content = shell.innerHTML;
    shell.className = "shell";
    shell.innerHTML = `
      <aside class="sidebar" aria-label="File Sharing navigation">
        <div class="brand">We<span class="m">Manage</span><span class="i">It</span></div>
        <div class="nav-label">File Sharing</div>
        <nav>${nav
          .map(
            ([n, h, d, c]) =>
              `<a href="${h}" class="${n === page ? "active" : ""}" ${n === page ? 'aria-current="page"' : ""}>${icon(d)}<span>${n}</span>${c ? `<span class="count">${c}</span>` : ""}</a>`,
          )
          .join("")}</nav>
        <div class="nav-label">Also In Identity &amp; Access</div>
        <nav><a href="share-users.html">${icon(I.users)}<span>Users (Share User Kind)</span></a></nav>
      </aside>
      <div class="main-shell">
        <header class="topbar">
          <div class="area-switch">File Sharing <small>▾</small></div>
          <input class="search" type="search" placeholder="Search everything (Ctrl+K)" aria-label="Search">
          <div class="right">
            <button title="Wiki">Wiki</button>
            <button title="Notifications">Alerts · 2</button>
            <span class="avatar" title="Kyle (Administrator)">KY</span>
          </div>
        </header>
        <main>${content}</main>
      </div>`;
  }

  const toggle = document.createElement("button");
  toggle.className = "theme-toggle";
  const label = () =>
    (toggle.textContent =
      (root.dataset.theme ||
        (matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light")) === "dark"
        ? "Light Theme"
        : "Dark Theme");
  toggle.onclick = () => {
    const dark =
      (root.dataset.theme ||
        (matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light")) === "dark";
    root.dataset.theme = dark ? "light" : "dark";
    try { localStorage.setItem("wmi-mock-theme", root.dataset.theme); } catch (e) {}
    label();
  };
  label();
  document.body.appendChild(toggle);

  // Tabs: [role=tablist] buttons with aria-controls; hash selects a tab.
  document.querySelectorAll("[role=tablist]").forEach((list) => {
    const tabs = [...list.querySelectorAll("[role=tab]")];
    const select = (tab) => {
      tabs.forEach((t) => {
        const on = t === tab;
        t.setAttribute("aria-selected", on);
        document.getElementById(t.getAttribute("aria-controls")).hidden = !on;
      });
    };
    tabs.forEach((t) => (t.onclick = () => { select(t); history.replaceState(null, "", "#" + t.dataset.hash); }));
    const fromHash = tabs.find((t) => t.dataset.hash === location.hash.slice(1));
    select(fromHash || tabs[0]);
  });

  // Dialogs: [data-open=id] shows .backdrop#id; [data-close] hides it.
  document.querySelectorAll("[data-open]").forEach((b) =>
    (b.onclick = () => (document.getElementById(b.dataset.open).hidden = false)));
  document.querySelectorAll("[data-close]").forEach((b) =>
    (b.onclick = () => (b.closest(".backdrop").hidden = true)));
  document.querySelectorAll(".backdrop").forEach((d) => {
    if (location.hash === "#" + d.id) d.hidden = false;
  });

  // Choice cards: one pressed per group; data-show names the section to show.
  document.querySelectorAll("[data-choices]").forEach((group) => {
    const cards = [...group.querySelectorAll(".choice")];
    const pick = (c) => {
      cards.forEach((x) => {
        x.setAttribute("aria-pressed", x === c);
        if (x.dataset.show) document.getElementById(x.dataset.show).hidden = x !== c;
      });
    };
    cards.forEach((c) => (c.onclick = () => pick(c)));
    pick(cards.find((c) => c.getAttribute("aria-pressed") === "true") || cards[0]);
  });

  // Simulated actions.
  document.querySelectorAll("[data-sim]").forEach((b) =>
    b.addEventListener("click", () => {
      const old = b.textContent;
      b.textContent = b.dataset.sim;
      setTimeout(() => (b.textContent = old), 1400);
    }));
})();
