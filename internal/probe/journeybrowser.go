package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/cascadia"
)

// Browser journeys: a list of plain actions in a headless Chromium, never a
// script. Each run has a browser context of its own (cookies and storage
// end with it), and every request the page makes is held until its host is
// found on the journey's list. What the page may connect to at all is decided
// outside the browser (journeynet.go); the rest here explains a refusal and
// stops it early.

func init() {
	Register(TypeBrowserJourney, checkBrowserJourney)
	RegisterValidator(TypeBrowserJourney, func(s *Spec) error {
		if err := validateJourney(s, true); err != nil {
			return err
		}
		return validRemoteBrowser(s.RemoteBrowser)
	})
}

// BrowserActions are what a step may do: open an address, click, fill or
// select in the element Selector finds, press a key (Value), wait for
// Selector to show, or only check what the step expects.
var BrowserActions = []string{"open", "click", "fill", "select", "press", "wait", "check"}

// browserKeys are the keys a press step knows, with their codes.
var browserKeys = map[string]int{"Enter": 13, "Tab": 9, "Escape": 27, "ArrowDown": 40, "ArrowUp": 38, "ArrowLeft": 37, "ArrowRight": 39, "Backspace": 8}

const (
	// journeyStepWait is how long a step waits for its element and for
	// what it expects, when it sets no time of its own.
	journeyStepWait = 10 * time.Second
	// Limits on what a page may load in one run.
	journeyPageRequests = 1000
	journeyPageBytes    = 64 << 20
	journeyKeptRequests = 40
	journeyKeptConsole  = 20
)

func (st *JourneyStep) validateBrowser(hosts []string) error {
	if st.Action == "" && st.URL != "" {
		st.Action = "open"
	}
	if !slices.Contains(BrowserActions, st.Action) {
		return fmt.Errorf("Choose what to do: %s", strings.Join(BrowserActions, ", "))
	}
	if st.Method != "" || st.Body != "" || len(st.Headers) > 0 || st.BodyEncoding != "" {
		return errors.New("Methods, headers and bodies belong to HTTP journeys")
	}
	if err := ValidAccepted(st.AcceptedStatusCodes); err != nil {
		return err
	}
	needs := slices.Contains([]string{"click", "fill", "select", "wait"}, st.Action)
	if needs {
		if _, err := cascadia.ParseGroup(st.Selector); err != nil || st.Selector == "" {
			return errors.New("Name the element with a CSS selector")
		}
	}
	switch st.Action {
	case "open":
		return st.validURL(hosts)
	case "press":
		if _, ok := browserKeys[st.Value]; !ok {
			return errors.New("Press Enter, Tab, Escape, Backspace or an arrow key")
		}
	case "fill":
		if passwordish(st.Selector) && !journeyVar.MatchString(st.Value) {
			return errors.New("This looks like a password field: put the password in a secret and write {{NAME}} here")
		}
	case "check":
		if len(st.Expects) == 0 {
			return errors.New("Say what the page should show")
		}
	}
	return nil
}

func passwordish(selector string) bool {
	s := strings.ToLower(selector)
	return strings.Contains(s, "password") || strings.Contains(s, "passwd") || strings.Contains(s, "secret") || strings.Contains(s, "otp")
}

func checkBrowserJourney(ctx context.Context, s *Spec, env *Env) Result {
	if s.Journey == nil {
		return fail("the journey has no steps")
	}
	select {
	case browserSlots <- struct{}{}:
		defer func() { <-browserSlots }()
	case <-ctx.Done():
		return fail("timed out waiting for a free browser")
	}
	run := newJourneyRun(s)
	way, err := newPageNet(ctx, s, env, run.hosts, journeyLocal(s))
	if err != nil {
		return fail("%s", err)
	}
	defer way.close()
	c, err := browserConnect(ctx, s, env, journeyBrowserFlags(way.proxy)...)
	if err != nil {
		return fail("%s", err)
	}
	defer c.close(ctx)
	p, err := openJourneyPage(ctx, c, s, way, run)
	if err != nil {
		return fail("browser: %s", run.mask(err.Error()))
	}
	defer p.dispose(ctx)
	r := run.steps(ctx, s, p.do, p.detail)
	if (!r.Up || s.Journey.ScreenshotAlways) && s.Journey.Screenshot && ctx.Err() == nil {
		r.Screenshot = p.picture(ctx)
	}
	return r
}

// journeyLocal says whether the browser is this process's own and can use its
// proxy (tests replace it).
var journeyLocal = func(s *Spec) bool { return s.RemoteBrowser == "" }

// journeyPage is a journey's page and what it did.
type journeyPage struct {
	c       *cdpConn
	net     *pageNet
	run     *journeyRun
	spec    *Spec
	context string
	target  string
	sess    string

	mu       sync.Mutex
	cert     *Cert
	loading  bool
	loads    int
	status   int
	navError string
	open     map[string]*PageRequest
	began    map[string]float64
	done     []PageRequest
	count    int
	bytes    int64
	console  []string
	blocked  []string
	t0       float64
}

func openJourneyPage(ctx context.Context, c *cdpConn, s *Spec, way *pageNet, run *journeyRun) (*journeyPage, error) {
	p := &journeyPage{c: c, net: way, run: run, spec: s, open: map[string]*PageRequest{}, began: map[string]float64{}}
	way.refused = func(host string) { p.block(clipText(host, 100)) }
	var made struct {
		BrowserContextID string `json:"browserContextId"`
	}
	if err := c.call(ctx, "", "Target.createBrowserContext", map[string]any{"disposeOnDetach": true, "proxyServer": way.proxy, "proxyBypassList": "<-loopback>"}, &made); err != nil {
		return nil, fmt.Errorf("open a private window: %w", err)
	}
	p.context = made.BrowserContextID
	var t struct {
		TargetID string `json:"targetId"`
	}
	if err := c.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": p.context}, &t); err != nil {
		p.dispose(ctx)
		return nil, fmt.Errorf("open a page: %w", err)
	}
	p.target = t.TargetID
	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": p.target, "flatten": true}, &att); err != nil {
		p.dispose(ctx)
		return nil, fmt.Errorf("attach to the page: %w", err)
	}
	p.sess = att.SessionID
	// A window or worker the page starts would not be held: it is closed at
	// once.
	c.watch("", func(method string, params json.RawMessage) {
		if method == "Target.targetCreated" {
			go p.other(ctx, params)
		}
	})
	if err := p.prepare(ctx, p.sess); err != nil {
		p.dispose(ctx)
		return nil, err
	}
	// Not every browser service offers these two.
	_ = c.call(ctx, "", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil)
	_ = c.call(ctx, "", "Browser.setDownloadBehavior", map[string]any{"behavior": "deny", "browserContextId": p.context}, nil)
	return p, nil
}

// journeyShield runs in every frame before the page's own scripts. It is a
// courtesy, not the guard (that is pageNet): WebSockets to other hosts fail
// at once, peer connections and shared and service workers look unsupported,
// what would open in a new window opens in place, and shadow roots stay open
// so that a picture can be masked.
const journeyShield = `(()=>{const hosts=%s;
const ok=u=>{try{const a=new URL(u,location.href);if(a.username||a.password)return false;const p=a.port||(/^(wss|https):$/.test(a.protocol)?'443':'80');
return hosts.some(h=>{const i=h.lastIndexOf(':');const port=i>0&&/^\d+$/.test(h.slice(i+1))?h.slice(i+1):'';const n=port?h.slice(0,i):h;
if(port&&port!==p)return false;return n.startsWith('*.')?a.hostname.endsWith(n.slice(1))&&a.hostname.length>n.length-1:a.hostname===n})}catch{return false}};
const W=window.WebSocket;if(W){const S=function(u,q){if(!ok(u))throw new DOMException('This journey may not reach that host','SecurityError');return q===undefined?new W(u):new W(u,q)};
S.prototype=W.prototype;try{Object.defineProperty(W.prototype,'constructor',{value:S})}catch{}for(const k of['CONNECTING','OPEN','CLOSING','CLOSED'])S[k]=W[k];try{Object.defineProperty(window,'WebSocket',{value:S})}catch{}}
for(const k of['RTCPeerConnection','webkitRTCPeerConnection','WebTransport'])try{Object.defineProperty(window,k,{value:undefined})}catch{}
try{delete Navigator.prototype.serviceWorker;delete window.SharedWorker}catch{}
const as=Element.prototype.attachShadow;if(as)Element.prototype.attachShadow=function(o){return as.call(this,{...o,mode:'open'})};
try{Object.defineProperty(window,'open',{value:u=>{if(u&&ok(u))location.assign(u);return null}})}catch{}
const here=e=>{for(const n of e.composedPath())if(typeof n.target==='string'&&n.target&&n.setAttribute)n.setAttribute('target','_self')};
addEventListener('click',here,true);addEventListener('auxclick',e=>e.preventDefault(),true);addEventListener('submit',here,true);
const sub=HTMLFormElement.prototype.submit;HTMLFormElement.prototype.submit=function(){this.setAttribute('target','_self');return sub.call(this)}})()`

// prepare guards one session: the page's own, or a frame's in a process of
// its own.
func (p *journeyPage) prepare(ctx context.Context, sess string) error {
	p.c.watch(sess, func(method string, params json.RawMessage) {
		switch method {
		case "Fetch.requestPaused":
			go p.paused(ctx, sess, params)
		case "Target.attachedToTarget":
			go p.attached(ctx, sess, params)
		case "Page.javascriptDialogOpening":
			go p.c.call(ctx, sess, "Page.handleJavaScriptDialog", map[string]any{"accept": false}, nil)
		default:
			p.event(method, params)
		}
	})
	if p.spec.IgnoreTLS {
		if err := p.c.call(ctx, sess, "Security.setIgnoreCertificateErrors", map[string]any{"ignore": true}, nil); err != nil {
			return err
		}
	}
	hosts, _ := json.Marshal(p.run.hosts)
	for _, x := range []struct {
		method string
		params map[string]any
	}{
		{"Fetch.enable", map[string]any{"patterns": []map[string]any{{"urlPattern": "*"}}}},
		{"Target.setAutoAttach", map[string]any{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}},
		{"Network.enable", map[string]any{}},
		{"Network.setBypassServiceWorker", map[string]any{"bypass": true}},
		{"Page.enable", map[string]any{}},
		{"Runtime.enable", map[string]any{}},
		{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": fmt.Sprintf(journeyShield, hosts)}},
	} {
		if err := p.c.call(ctx, sess, x.method, x.params, nil); err != nil {
			return fmt.Errorf("%s: %w", x.method, err)
		}
	}
	return nil
}

// attached guards what the page starts before it runs. A frame gets the
// same guard; a worker, whose requests cannot be held, never starts.
func (p *journeyPage) attached(ctx context.Context, parent string, params json.RawMessage) {
	var ev struct {
		SessionID  string `json:"sessionId"`
		TargetInfo struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
		} `json:"targetInfo"`
	}
	if json.Unmarshal(params, &ev) != nil || ev.SessionID == "" {
		return
	}
	if ev.TargetInfo.Type == "iframe" {
		// One whose own request was refused is gone by now.
		if p.prepare(ctx, ev.SessionID) == nil {
			_ = p.c.call(ctx, ev.SessionID, "Runtime.runIfWaitingForDebugger", map[string]any{}, nil)
		}
		return
	}
	p.block("a " + clipText(ev.TargetInfo.Type, 40) + " the page tried to start")
	if ev.TargetInfo.Type == "page" {
		_ = p.c.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": ev.TargetInfo.TargetID}, nil)
	}
}

// other closes what else the page started in its window: other pages, and
// shared and service workers.
func (p *journeyPage) other(ctx context.Context, params json.RawMessage) {
	var ev struct {
		TargetInfo struct {
			TargetID         string `json:"targetId"`
			Type             string `json:"type"`
			BrowserContextID string `json:"browserContextId"`
		} `json:"targetInfo"`
	}
	if json.Unmarshal(params, &ev) != nil || ev.TargetInfo.BrowserContextID != p.context || ev.TargetInfo.TargetID == p.target {
		return
	}
	switch ev.TargetInfo.Type {
	case "iframe", "tab", "worker", "browser":
		// Frames and dedicated workers are attached to with the page.
		return
	case "page":
		p.block("a new window")
	case "service_worker", "shared_worker":
		p.block("a " + ev.TargetInfo.Type + " the page tried to start")
	}
	// The browser's own parts go too, without a word in the report.
	_ = p.c.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": ev.TargetInfo.TargetID}, nil)
}

func (p *journeyPage) block(what string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.blocked) < 20 && !slices.Contains(p.blocked, what) {
		p.blocked = append(p.blocked, what)
	}
}

// dispose ends the private window with its cookies and storage.
func (p *journeyPage) dispose(ctx context.Context) {
	if p.context == "" {
		return
	}
	// The check's time may be up; the window is closed all the same.
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = p.c.call(cctx, "", "Target.disposeBrowserContext", map[string]any{"browserContextId": p.context}, nil)
}

// allowed says whether the page may ask for raw: its host is on the list.
func (p *journeyPage) allowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "data", "blob", "about":
		return true
	case "http", "https":
	default:
		return false
	}
	p.mu.Lock()
	p.count++
	over := p.count > journeyPageRequests || p.bytes > journeyPageBytes
	p.mu.Unlock()
	if over {
		p.block("more than a page may load in one run")
		return false
	}
	if !addressAllowed(p.run.hosts, u) {
		p.block(strings.ToLower(u.Host))
		return false
	}
	return true
}

// event keeps what the report shows of the page's life.
func (p *journeyPage) event(method string, params json.RawMessage) {
	var ev struct {
		FrameID   string  `json:"frameId"`
		RequestID string  `json:"requestId"`
		LoaderID  string  `json:"loaderId"`
		Type      string  `json:"type"`
		Timestamp float64 `json:"timestamp"`
		ErrorText string  `json:"errorText"`
		Canceled  bool    `json:"canceled"`
		Length    float64 `json:"encodedDataLength"`
		Request   struct {
			Method string `json:"method"`
			URL    string `json:"url"`
		} `json:"request"`
		Response struct {
			Status int `json:"status"`
		} `json:"response"`
		Args []struct {
			Value       any    `json:"value"`
			Description string `json:"description"`
		} `json:"args"`
		ExceptionDetails struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	switch method {
	case "Network.webSocketCreated":
		if !p.net.local {
			p.block("a WebSocket, which a remote browser cannot open")
		}
		return
	case "Page.frameStartedLoading", "Page.frameStoppedLoading", "Network.requestWillBeSent", "Network.responseReceived", "Network.loadingFinished",
		"Network.loadingFailed", "Runtime.consoleAPICalled", "Runtime.exceptionThrown":
	default:
		return
	}
	if json.Unmarshal(params, &ev) != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch method {
	case "Page.frameStartedLoading":
		if ev.FrameID == p.target {
			p.loading = true
		}
	case "Page.frameStoppedLoading":
		if ev.FrameID == p.target {
			p.loading = false
			p.loads++
		}
	case "Network.requestWillBeSent":
		if p.t0 == 0 {
			p.t0 = ev.Timestamp
		}
		if len(p.open) > journeyPageRequests {
			return
		}
		p.open[ev.RequestID] = &PageRequest{Method: clipText(ev.Request.Method, 10), URL: p.shown(ev.Request.URL), Type: clipText(ev.Type, 20), StartMs: int((ev.Timestamp - p.t0) * 1000)}
		p.began[ev.RequestID] = ev.Timestamp
	case "Network.responseReceived":
		if q := p.open[ev.RequestID]; q != nil {
			q.Status = ev.Response.Status
		}
		if ev.Type == "Document" && ev.FrameID == p.target {
			p.status, p.navError = ev.Response.Status, ""
		}
	case "Network.loadingFinished", "Network.loadingFailed":
		q := p.open[ev.RequestID]
		if q == nil {
			return
		}
		delete(p.open, ev.RequestID)
		q.DurationMs = int((ev.Timestamp - p.began[ev.RequestID]) * 1000)
		delete(p.began, ev.RequestID)
		q.Bytes = int64(ev.Length)
		p.bytes += q.Bytes
		if method == "Network.loadingFailed" && !ev.Canceled {
			q.Error = clipText(ev.ErrorText, 100)
		}
		if len(p.done) < journeyPageRequests && !strings.HasPrefix(q.URL, "data:") {
			p.done = append(p.done, *q)
		}
	case "Runtime.consoleAPICalled":
		if ev.Type != "error" && ev.Type != "assert" {
			return
		}
		parts := []string{}
		for _, a := range ev.Args {
			if s, ok := a.Value.(string); ok {
				parts = append(parts, s)
			} else if a.Description != "" {
				parts = append(parts, a.Description)
			} else if a.Value != nil {
				parts = append(parts, fmt.Sprint(a.Value))
			}
		}
		p.says(strings.Join(parts, " "))
	case "Runtime.exceptionThrown":
		text := ev.ExceptionDetails.Exception.Description
		if text == "" {
			text = ev.ExceptionDetails.Text
		}
		line, _, _ := strings.Cut(text, "\n")
		p.says(line)
	}
}

// says keeps an error the page wrote; the caller holds mu.
func (p *journeyPage) says(text string) {
	if text = strings.TrimSpace(text); text != "" && len(p.console) < journeyKeptConsole {
		p.console = append(p.console, clipText(text, 2000))
	}
}

// shown is an address without its query, fragment and credentials, which
// may hold tokens.
func (p *journeyPage) shown(raw string) string {
	if strings.HasPrefix(raw, "data:") {
		return "data:"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return clipText(u.Scheme+"://"+u.Host+u.EscapedPath(), 300)
}

// detail adds the page's requests and errors: every failed request, then
// the slowest, in the order they began.
func (p *journeyPage) detail(out *JourneyResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	list := slices.Clone(p.done)
	bad := func(q PageRequest) bool { return q.Error != "" || q.Status >= 400 }
	slices.SortStableFunc(list, func(a, b PageRequest) int {
		if bad(a) != bad(b) {
			if bad(a) {
				return -1
			}
			return 1
		}
		return b.DurationMs - a.DurationMs
	})
	list = list[:min(len(list), journeyKeptRequests)]
	slices.SortStableFunc(list, func(a, b PageRequest) int { return a.StartMs - b.StartMs })
	for i := range list {
		list[i].URL = p.run.mask(list[i].URL)
	}
	out.Requests = list
	for _, line := range p.console {
		out.Console = append(out.Console, clipText(p.run.mask(line), 300))
	}
	for _, what := range p.blocked {
		out.Blocked = append(out.Blocked, clipText(p.run.mask(what), 100))
	}
	if p.run.cert == nil {
		p.run.cert = p.cert
	}
}

// eval runs one of this file's own functions in the page with args.
func (p *journeyPage) eval(ctx context.Context, fn string, out any, args ...any) error {
	list, _ := json.Marshal(append([]any{}, args...))
	var ev struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := p.c.call(ctx, p.sess, "Runtime.evaluate", map[string]any{"expression": "(" + fn + ")(..." + string(list) + ")", "returnByValue": true}, &ev); err != nil {
		return err
	}
	if ev.ExceptionDetails != nil {
		return errors.New("the page did not answer")
	}
	if out == nil || len(ev.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(ev.Result.Value, out)
}

// What a step does in the page. Each answers "" when it is done, "wait"
// while the element is not there or not shown, or why it cannot be done.
const (
	jsClick = `(s)=>{const e=document.querySelector(s);if(!e||!e.getClientRects().length)return'wait';if(e.disabled)return'wait';e.scrollIntoView({block:'center'});e.click();return''}`
	jsFill  = `(s,v,secret)=>{const e=document.querySelector(s);if(!e||!e.getClientRects().length||e.disabled)return'wait';if(secret)e.__wmiSecret=true;e.focus();
if(e.isContentEditable){e.textContent=v}else{const t=e instanceof HTMLTextAreaElement?HTMLTextAreaElement:HTMLInputElement;if(!(e instanceof t))return'not a field to fill';
if(e.type==='file')return'files cannot be chosen';Object.getOwnPropertyDescriptor(t.prototype,'value').set.call(e,v)}
e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}));return''}`
	jsSelect = `(s,v)=>{const e=document.querySelector(s);if(!e||e.disabled)return'wait';if(!(e instanceof HTMLSelectElement))return'not a list to choose from';
const o=[...e.options].find(o=>o.value===v||o.text.trim()===v);if(!o)return'wait';e.value=o.value;e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}));return''}`
	jsWait = `(s)=>{const e=document.querySelector(s);return e&&e.getClientRects().length?'':'wait'}`
	jsRead = `(s,a)=>{const e=document.querySelector(s);if(!e)return null;if(!a)return(e.innerText??e.textContent??'').trim();if(a==='value')return String(e.value??'');return e.getAttribute(a)}`
	jsHTML = `()=>document.documentElement.outerHTML.slice(0,1048576)`
	jsPage = `()=>({url:location.href,title:document.title})`
	// jsMask hides what a picture must not show: password fields and the
	// fields a step filled from a secret (by element, and by the steps'
	// selectors in case the page made them anew), then the values wherever
	// else they stand, shadow roots included. What still shows one, such as
	// a value split over several elements, and what cannot be looked into
	// is hidden.
	jsMask = `(vals,fields)=>{const has=t=>!!t&&vals.some(v=>t.includes(v));const cut=t=>vals.reduce((x,v)=>x.split(v).join('***'),t);
const keep=['src','srcset','href','style','class','id','action'];
const root=r=>{for(const s of fields)try{for(const e of r.querySelectorAll(s))e.__wmiSecret=true}catch{}
const all=[...r.querySelectorAll('*')];
for(const e of all){if(e.shadowRoot)root(e.shadowRoot);
if(/^(IFRAME|FRAME|OBJECT|EMBED|CANVAS|VIDEO)$/.test(e.tagName))e.style.visibility='hidden';
for(const a of [...e.attributes])if(!keep.includes(a.name)&&has(a.value))e.setAttribute(a.name,cut(a.value));
if(e instanceof HTMLInputElement||e instanceof HTMLTextAreaElement){if(e.type==='password'||e.__wmiSecret||has(e.value))try{e.value='***'}catch{e.style.visibility='hidden'}}
else if(e.__wmiSecret)e.style.visibility='hidden'}
const w=document.createTreeWalker(r,NodeFilter.SHOW_TEXT);const l=[];while(w.nextNode())l.push(w.currentNode);
for(const n of l)if(has(n.data))n.data=cut(n.data);
for(const e of all)if(!/^(HTML|HEAD|SCRIPT|STYLE)$/.test(e.tagName)&&has(e.textContent)&&![...e.children].some(c=>has(c.textContent)))e.style.visibility='hidden'};
root(document);return true}`
)

// do runs one step.
func (p *journeyPage) do(ctx context.Context, st *JourneyStep, out *StepResult) error {
	if st.TimeoutMs == 0 && st.Action != "open" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, journeyStepWait)
		defer cancel()
	}
	value, err := p.run.fill(st.Value, nil)
	if err != nil {
		return err
	}
	p.mu.Lock()
	loads := p.loads
	p.mu.Unlock()
	switch st.Action {
	case "open":
		u, err := p.run.address(st.URL)
		if err != nil {
			return err
		}
		p.net.open(u.Hostname())
		p.mu.Lock()
		p.status = 0
		p.mu.Unlock()
		var nav struct {
			ErrorText string `json:"errorText"`
			LoaderID  string `json:"loaderId"`
		}
		if err := p.c.call(ctx, p.sess, "Page.navigate", map[string]any{"url": u.String()}, &nav); err != nil {
			return err
		}
		if nav.ErrorText != "" {
			if why := p.net.reason(u.Hostname()); why != "" {
				return errors.New(why)
			}
			return errors.New(nav.ErrorText)
		}
		// Without a loader the address is on the page that is open.
		if err := p.settled(ctx, loads, nav.LoaderID != ""); err != nil {
			return err
		}
	case "click":
		err = p.act(ctx, st, jsClick, st.Selector)
	case "fill":
		err = p.act(ctx, st, jsFill, st.Selector, value, journeyVar.MatchString(st.Value))
	case "select":
		err = p.act(ctx, st, jsSelect, st.Selector, value)
	case "wait":
		err = p.act(ctx, st, jsWait, st.Selector)
	case "press":
		err = p.press(ctx, st.Value)
	}
	if err != nil {
		return err
	}
	if st.Action == "click" || st.Action == "press" {
		// It may lead to another page.
		if err := p.settled(ctx, loads, false); err != nil {
			return err
		}
	}
	p.mu.Lock()
	out.Status = p.status
	p.mu.Unlock()
	if out.Status != 0 && (st.Action == "open" || len(st.AcceptedStatusCodes) > 0) && !AcceptedStatus(out.Status, st.AcceptedStatusCodes) {
		return fmt.Errorf("the page answered %d", out.Status)
	}
	// A page fills in after it loads: what is expected may take a moment.
	began := time.Now()
	get := func(ctx context.Context, from, expr, attribute string) (string, bool, error) {
		return p.get(ctx, from, expr, attribute, began)
	}
	var last error
	for {
		err := p.run.judge(ctx, st, get)
		if err == nil {
			return nil
		}
		if ctx.Err() == nil {
			last = err
		}
		if !pause(ctx, 200*time.Millisecond) {
			if last != nil {
				return stepError{last}
			}
			return err
		}
	}
}

func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func (p *journeyPage) act(ctx context.Context, st *JourneyStep, fn string, args ...any) error {
	for {
		var said string
		err := p.eval(ctx, fn, &said, args...)
		switch {
		case err == nil && said == "":
			return nil
		case err == nil && said != "wait":
			return fmt.Errorf("the element %s is %s", clipText(st.Selector, 80), said)
		}
		if !pause(ctx, 100*time.Millisecond) {
			return stepError{fmt.Errorf("the element %s did not show", clipText(st.Selector, 80))}
		}
	}
}

func (p *journeyPage) press(ctx context.Context, key string) error {
	code := browserKeys[key]
	down := map[string]any{"type": "rawKeyDown", "key": key, "code": key, "windowsVirtualKeyCode": code}
	if key == "Enter" {
		down["type"], down["text"] = "keyDown", "\r"
	}
	if err := p.c.call(ctx, p.sess, "Input.dispatchKeyEvent", down, nil); err != nil {
		return err
	}
	return p.c.call(ctx, p.sess, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": key, "code": key, "windowsVirtualKeyCode": code}, nil)
}

// settled waits for a load to end: the one that must follow, or one that
// began within a moment of the action.
func (p *journeyPage) settled(ctx context.Context, before int, must bool) error {
	began := time.Now()
	for {
		p.mu.Lock()
		loading, loads, bad := p.loading, p.loads, p.bytes > journeyPageBytes
		p.mu.Unlock()
		if bad {
			return errors.New("the page is too large")
		}
		if !loading && (loads > before || !must && time.Since(began) > 300*time.Millisecond) {
			return nil
		}
		if !pause(ctx, 50*time.Millisecond) {
			return errors.New("the page did not finish loading")
		}
	}
}

func (p *journeyPage) get(ctx context.Context, from, expr, attribute string, began time.Time) (string, bool, error) {
	switch from {
	case "status":
		p.mu.Lock()
		defer p.mu.Unlock()
		return strconv.Itoa(p.status), true, nil
	case "duration":
		return strconv.Itoa(ms(time.Since(began))), true, nil
	case "url", "title":
		var v struct{ URL, Title string }
		if err := p.eval(ctx, jsPage, &v); err != nil {
			return "", false, err
		}
		if from == "url" {
			return v.URL, true, nil
		}
		return v.Title, true, nil
	case "css":
		var v *string
		if err := p.eval(ctx, jsRead, &v, expr, attribute); err != nil {
			return "", false, err
		}
		if v == nil {
			return "", false, nil
		}
		return *v, true, nil
	case "regex":
		var v string
		if err := p.eval(ctx, jsHTML, &v); err != nil {
			return "", false, err
		}
		return regexIn(v, expr)
	case "cookie":
		var v struct {
			Cookies []struct{ Name, Value string } `json:"cookies"`
		}
		if err := p.c.call(ctx, p.sess, "Network.getCookies", map[string]any{}, &v); err != nil {
			return "", false, err
		}
		for _, c := range v.Cookies {
			if c.Name == expr {
				return c.Value, true, nil
			}
		}
		return "", false, nil
	}
	return "", false, fmt.Errorf("cannot look for a %s in a page", from)
}

// picture is the page as the failed step left it, with the journey's
// values hidden. Without that, no picture is taken.
func (p *journeyPage) picture(ctx context.Context) []byte {
	vals := []string{}
	for _, v := range p.run.vars {
		if len(v) >= 3 {
			vals = append(vals, v)
		}
	}
	slices.SortFunc(vals, func(a, b string) int { return len(b) - len(a) })
	// Values too short to look for are hidden with the field they are in.
	fields := []string{}
	for _, st := range p.spec.Journey.Steps {
		if (st.Action == "fill" || st.Action == "select") && journeyVar.MatchString(st.Value) {
			fields = append(fields, st.Selector)
		}
	}
	var done bool
	if err := p.eval(ctx, jsMask, &done, vals, fields); err != nil || !done {
		return nil
	}
	return browserScreenshot(ctx, p.c, p.sess, 0)
}
