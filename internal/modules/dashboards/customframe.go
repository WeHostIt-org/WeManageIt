package dashboards

import (
	"errors"
	"fmt"
	"net/http"
)

// Custom panels (docs/design/observe-custom-panels.md) run their editor's
// HTML, CSS and script in this one fixed document, framed with
// sandbox="allow-scripts" and served with a sandbox policy of its own: the
// code runs in an opaque origin, without the viewer's cookies, storage or
// any network access, and gets the panel's data only by postMessage.

// PanelFramePolicy is the frame document's Content-Security-Policy.
const PanelFramePolicy = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval'; style-src 'unsafe-inline'; " +
	"img-src data: blob:; font-src data:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'"

// maxCustomCode is the most HTML, CSS or script one custom panel holds.
const maxCustomCode = 64 << 10

// panelFrame is the bootstrap: it waits for the host's render message,
// puts the HTML and CSS in place and runs the script with a small API.
// Messages go only to the parent, and only the documented kinds.
const panelFrame = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Custom panel</title>
<style>html,body{margin:0;padding:0;background:transparent;font:13px system-ui,sans-serif;overflow:hidden}#root{width:100%;height:100%}</style>
</head><body><div id="root"></div><style id="user-css"></style>
<script>
(function(){
  var root=document.getElementById("root"),css=document.getElementById("user-css"),last="",renderers=[],port=null,P=parent;
  function send(m){if(port)port.postMessage(m)}
  function fail(e){send({type:"error",message:String(e&&e.message||e).slice(0,500)})}
  var api={root:root,frames:[],options:{},width:0,height:0,theme:"light",timeZone:"",
    onRender:function(f){if(typeof f==="function")renderers.push(f)},
    setSummary:function(t){send({type:"summary",text:String(t).slice(0,2000)})},
    requestHeight:function(h){send({type:"size",height:Number(h)||0})}};
  function render(m){
    if(!m||m.type!=="render")return;
    api.frames=m.frames||[];api.options=m.options||{};api.width=m.width|0;api.height=m.height|0;api.theme=m.theme||"light";api.timeZone=m.timeZone||"";
    document.documentElement.dataset.theme=api.theme;
    var tc=String(m.textColor||"");if(/^(#[0-9a-fA-F]{3,8}|rgba?\([0-9., %]+\))$/.test(tc))document.body.style.color=tc;
    var code=String(m.html||"")+"\u0000"+String(m.css||"")+"\u0000"+String(m.script||"");
    try{
      if(code!==last){last=code;renderers=[];css.textContent=String(m.css||"");root.innerHTML=String(m.html||"");
        if(m.script){new Function("panel",String(m.script))(api)}}
      for(var i=0;i<renderers.length;i++)renderers[i](api);
    }catch(e){fail(e)}
  }
  // The host answers "ready" with a private port, taken once and only from
  // the parent; data arrives and replies go only through it.
  function connect(ev){
    if(ev.source!==P||port)return;var m=ev.data;if(!m||m.type!=="connect"||!ev.ports||!ev.ports[0])return;
    port=ev.ports[0];window.removeEventListener("message",connect);port.onmessage=function(e){render(e.data)};
  }
  window.addEventListener("message",connect);
  P.postMessage({type:"ready"},"*");
})();
</script></body></html>`

// PanelFrame serves the custom panel frame document. It holds no data and
// needs no session, so public dashboards may frame it too.
func PanelFrame(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", PanelFramePolicy)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
	h.Del("Cross-Origin-Opener-Policy")
	fmt.Fprint(w, panelFrame)
}

// checkCustom checks a custom panel: the usual panel settings, with its
// HTML, CSS and script as text of up to 64 KiB each.
func checkCustom(c config) error {
	if err := checkPanelWith()(c); err != nil {
		return err
	}
	opts, _ := c["options"].(map[string]any)
	for _, k := range []string{"html", "css", "script"} {
		v, ok := opts[k]
		if !ok || v == nil {
			continue
		}
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("options.%s must be text", k)
		}
		if len(s) > maxCustomCode {
			return fmt.Errorf("options.%s holds up to %d KiB", k, maxCustomCode>>10)
		}
	}
	return nil
}

// checkCanvas checks a canvas panel's element links like other links.
func checkCanvas(c config) error {
	if err := checkPanelWith()(c); err != nil {
		return err
	}
	opts, _ := c["options"].(map[string]any)
	root, _ := opts["root"].(map[string]any)
	n := 0
	var walk func(v any) error
	walk = func(v any) error {
		list, ok := v.([]any)
		if v != nil && !ok {
			return errors.New("canvas elements must be a list")
		}
		for _, it := range list {
			el, ok := it.(map[string]any)
			if !ok {
				return errors.New("each canvas element must be an object")
			}
			if n++; n > 200 {
				return errors.New("a canvas holds up to 200 elements")
			}
			if links, ok := el["links"].([]any); ok {
				for _, l := range links {
					if lm, ok := l.(map[string]any); ok {
						if u, ok := lm["url"].(string); ok {
							if err := safeLink(u); err != nil {
								return err
							}
						}
					}
				}
			}
			if err := walk(el["elements"]); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(root["elements"])
}
