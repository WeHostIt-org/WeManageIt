// WeManageIt Web Analytics. Sets no cookie, stores nothing in the browser
// and reads nothing that could identify it.
(function (w, d) {
  var s = d.currentScript;
  if (!s) return;
  var key = s.getAttribute("data-site"),
    to = new URL("collect", s.src).href,
    n = navigator,
    last;
  if (!key || (s.getAttribute("data-signals") !== "off" && (n.globalPrivacyControl || n.doNotTrack === "1"))) return;
  function send(kind, name) {
    var body = JSON.stringify({ site: key, kind: kind, url: location.href, referrer: kind === "view" && !last ? d.referrer : "", name: name || "" });
    try {
      fetch(to, { method: "POST", body: body, keepalive: true, credentials: "omit", mode: "cors" }).catch(function () {});
    } catch (e) {}
  }
  function view() {
    var at = location.pathname + location.search;
    if (at === last || d.visibilityState === "prerender") return;
    send("view");
    last = at;
  }
  var push = history.pushState;
  history.pushState = function () {
    push.apply(this, arguments);
    view();
  };
  w.addEventListener("popstate", view);
  w.addEventListener("pagehide", function () {
    send("leave");
  });
  d.addEventListener("visibilitychange", function () {
    if (d.visibilityState === "visible") view();
  });
  function link(e) {
    var a = e.target && e.target.closest && e.target.closest("a[href]");
    if (!a || !/^https?:$/.test(a.protocol)) return;
    if (/\.(pdf|zip|gz|tgz|7z|rar|dmg|pkg|exe|msi|deb|rpm|apk|iso|csv|xlsx?|docx?|pptx?|mp3|mp4)$/i.test(a.pathname)) send("download", a.origin + a.pathname);
    else if (a.host !== location.host) send("outbound", a.origin + a.pathname);
  }
  d.addEventListener("click", link);
  d.addEventListener("auxclick", link);
  w.wmiAnalytics = function (name) {
    send("event", String(name));
  };
  view();
})(window, document);
