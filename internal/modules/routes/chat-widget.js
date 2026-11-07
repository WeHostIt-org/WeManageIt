// WeManageIt chat widget. A site embeds a public Chat node's chat with
//   <script src="https://wmi.example.com/chat/widget.js" data-chat="/ops-assistant" data-token="pub_..." defer></script>
// optionally with data-title, data-position="left" and data-open. The
// widget lives in a shadow root, so the site's styles and the widget's
// never meet, and it keeps its session ID in localStorage.
(function () {
  "use strict";
  var script = document.currentScript;
  if (!script) return;
  var base = new URL(script.src).origin;
  var path = (script.getAttribute("data-chat") || "").replace(/^\/+/, "");
  if (!path) return;
  var escaped = path.split("/").map(encodeURIComponent).join("/");
  var infoURL = base + "/hooks/chat/" + escaped,
    messagesURL = base + "/chat/" + escaped + "/messages";
  var headers = { "Content-Type": "application/json" };
  if (script.getAttribute("data-token")) headers["X-Chat-Token"] = script.getAttribute("data-token");
  var key = "wmi-chat:" + base + "/" + path;
  var session;
  try {
    session = localStorage.getItem(key);
  } catch (e) {}
  if (!session) {
    session = crypto.randomUUID ? crypto.randomUUID() : String(Math.random()).slice(2) + Date.now();
    try {
      localStorage.setItem(key, session);
    } catch (e) {}
  }

  var host = document.createElement("div");
  host.setAttribute("data-wmi-chat", "");
  var root = host.attachShadow({ mode: "closed" });
  var left = script.getAttribute("data-position") === "left";
  root.innerHTML =
    "<style>" +
    ":host{all:initial}" +
    "*{box-sizing:border-box;font-family:'Segoe UI',system-ui,sans-serif}" +
    ".launch{position:fixed;bottom:20px;" + (left ? "left" : "right") + ":20px;width:52px;height:52px;border-radius:26px;border:0;" +
    "background:#2f6feb;color:#fff;cursor:pointer;box-shadow:0 4px 16px rgba(0,0,0,.25);z-index:2147483646;display:grid;place-items:center}" +
    ".launch:focus-visible,button:focus-visible,textarea:focus-visible{outline:2px solid #2f6feb;outline-offset:2px}" +
    ".panel{position:fixed;bottom:84px;" + (left ? "left" : "right") + ":20px;width:min(380px,calc(100vw - 32px));height:min(560px,calc(100vh - 110px));" +
    "background:#fff;color:#1b1f24;border:1px solid #d6dae0;border-radius:12px;box-shadow:0 12px 40px rgba(0,0,0,.2);display:none;flex-direction:column;overflow:hidden;z-index:2147483647}" +
    ".panel.open{display:flex}" +
    "header{display:flex;align-items:center;justify-content:space-between;padding:12px 14px;border-bottom:1px solid #e6e9ed;font-weight:600;font-size:15px}" +
    "header button{border:0;background:none;color:#59636e;cursor:pointer;font-size:13px;padding:4px 6px;border-radius:6px}" +
    "header button:hover{background:#f0f2f5}" +
    ".log{flex:1;overflow-y:auto;padding:14px;display:flex;flex-direction:column;gap:10px;font-size:14px;line-height:1.45}" +
    ".msg{max-width:85%;padding:8px 11px;border-radius:10px;white-space:pre-wrap;overflow-wrap:anywhere}" +
    ".bot{background:#f0f2f5;align-self:flex-start}" +
    ".me{background:#2f6feb;color:#fff;align-self:flex-end}" +
    ".note{align-self:flex-start;color:#59636e;font-size:12px}" +
    ".err{color:#b42318}" +
    "form{display:flex;gap:8px;padding:10px;border-top:1px solid #e6e9ed}" +
    "textarea{flex:1;resize:none;border:1px solid #d6dae0;border-radius:8px;padding:8px 10px;font-size:14px;max-height:120px;color:inherit;background:#fff}" +
    "form button{border:0;border-radius:8px;background:#2f6feb;color:#fff;padding:0 14px;font-size:14px;cursor:pointer}" +
    "form button:disabled{opacity:.5;cursor:default}" +
    "@media (prefers-color-scheme:dark){.panel{background:#16191d;color:#e6e9ed;border-color:#2c3239}" +
    "header,form{border-color:#2c3239}.bot{background:#22272e}textarea{background:#16191d;border-color:#2c3239}" +
    "header button{color:#9aa4ae}header button:hover{background:#22272e}.note{color:#9aa4ae}.err{color:#f97066}}" +
    "</style>" +
    '<button class="launch" type="button" aria-label="Open chat" aria-expanded="false">' +
    '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/></svg>' +
    "</button>" +
    '<section class="panel" role="dialog" aria-label="Chat">' +
    '<header><span class="title"></span><span><button type="button" class="new">Clear Conversation</button><button type="button" class="close" aria-label="Close chat">✕</button></span></header>' +
    '<div class="log" aria-live="polite"></div>' +
    '<form><textarea rows="1" aria-label="Message"></textarea><button type="submit">Send</button></form>' +
    "</section>";
  var $ = function (s) {
    return root.querySelector(s);
  };
  var launch = $(".launch"),
    panel = $(".panel"),
    log = $(".log"),
    form = $("form"),
    input = $("textarea"),
    send = $("form button");
  var info = null,
    busy = false;

  function add(cls, text) {
    var el = document.createElement("div");
    el.className = cls;
    el.textContent = text;
    log.appendChild(el);
    log.scrollTop = log.scrollHeight;
    return el;
  }
  function welcome() {
    log.textContent = "";
    if (info && info.welcome) add("msg bot", info.welcome);
  }
  function toggle(open) {
    panel.classList.toggle("open", open);
    launch.setAttribute("aria-expanded", String(open));
    if (open) input.focus();
  }
  launch.addEventListener("click", function () {
    toggle(!panel.classList.contains("open"));
  });
  $(".close").addEventListener("click", function () {
    toggle(false);
    launch.focus();
  });
  $(".new").addEventListener("click", function () {
    if (busy) return;
    session = crypto.randomUUID ? crypto.randomUUID() : String(Math.random()).slice(2) + Date.now();
    try {
      localStorage.setItem(key, session);
    } catch (e) {}
    welcome();
  });
  input.addEventListener("keydown", function (e) {
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      form.requestSubmit();
    }
  });

  fetch(infoURL, { headers: headers })
    .then(function (r) {
      return r.ok ? r.json() : Promise.reject(r);
    })
    .then(function (i) {
      info = i;
      $(".title").textContent = script.getAttribute("data-title") || i.title;
      panel.setAttribute("aria-label", i.title);
      input.placeholder = i.placeholder || "";
      welcome();
      document.body.appendChild(host);
      if (script.hasAttribute("data-open")) toggle(true);
    })
    .catch(function () {});

  form.addEventListener("submit", function (e) {
    e.preventDefault();
    var text = input.value.trim();
    if (!text || busy) return;
    busy = true;
    send.disabled = true;
    input.value = "";
    add("msg me", text);
    var reply = add("msg bot", "…"),
      got = "",
      note = null;
    function finish() {
      busy = false;
      send.disabled = false;
      if (note) note.remove();
      input.focus();
    }
    fetch(messagesURL, {
      method: "POST",
      headers: headers,
      body: JSON.stringify({ message: text, sessionId: session }),
    })
      .then(function (r) {
        if (!r.ok || !r.body) {
          return r
            .json()
            .catch(function () {
              return {};
            })
            .then(function (b) {
              throw new Error(b.error || "The assistant could not answer; try again");
            });
        }
        var reader = r.body.getReader(),
          dec = new TextDecoder(),
          buf = "";
        function handle(event, data) {
          if (event === "token") {
            got += data.text;
            reply.textContent = got;
          } else if (event === "tool") {
            if (!note) note = add("note", "");
            note.textContent = data.state === "start" ? "Using " + data.tool + "…" : "";
          } else if (event === "approval") {
            if (!note) note = add("note", "");
            note.textContent = "Waiting for approval to use " + data.tool + "…";
          } else if (event === "done") {
            reply.textContent = data.output || got;
          } else if (event === "error") {
            reply.textContent = data.error;
            reply.classList.add("err");
          }
          log.scrollTop = log.scrollHeight;
        }
        function pump() {
          return reader.read().then(function (res) {
            if (res.done) return;
            buf += dec.decode(res.value, { stream: true });
            var parts = buf.split("\n\n");
            buf = parts.pop();
            parts.forEach(function (block) {
              var event = "message",
                data = "";
              block.split("\n").forEach(function (l) {
                if (l.indexOf("event:") === 0) event = l.slice(6).trim();
                else if (l.indexOf("data:") === 0) data += l.slice(5).trim();
              });
              if (data) {
                try {
                  handle(event, JSON.parse(data));
                } catch (err) {}
              }
            });
            return pump();
          });
        }
        return pump();
      })
      .catch(function (err) {
        reply.textContent = err.message || "The assistant could not answer; try again";
        reply.classList.add("err");
      })
      .then(finish);
  });
})();
