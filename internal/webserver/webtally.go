package webserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"atemtallyserver/internal/protocols"

	"github.com/gorilla/websocket"
)

type wsClient struct {
	sid     string
	camIdx  int
	conn    *websocket.Conn
	writeMu sync.Mutex
}

func (c *wsClient) writeJSON(v any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	return c.conn.WriteJSON(v)
}

func (c *wsClient) closeGraceful() {
	c.writeMu.Lock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	_ = c.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, "server shutting down"))
	c.writeMu.Unlock()
	_ = c.conn.Close()
}

// WebTallyServer serves the offline-first mobile Web Tally HTML5 page and native WebSocket stream.
type WebTallyServer struct {
	Port           int
	OnClientUpdate func()
	GetSnapshot    func() []protocols.TallyItem

	mu         sync.RWMutex
	running    bool
	httpServer *http.Server
	listener   net.Listener
	wg         sync.WaitGroup

	clientsMu sync.RWMutex
	clients   map[string]*wsClient
	seq       atomic.Uint64
}

func NewWebTallyServer(port int, onClientUpdate func(), getSnapshot func() []protocols.TallyItem) *WebTallyServer {
	if port <= 0 {
		port = 8080
	}
	return &WebTallyServer{
		Port:           port,
		OnClientUpdate: onClientUpdate,
		GetSnapshot:    getSnapshot,
		clients:        make(map[string]*wsClient),
	}
}

func (w *WebTallyServer) Name() string { return "Web Tally Server" }

func (w *WebTallyServer) IsRunning() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.running
}

func (w *WebTallyServer) ActualPort() int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.listener != nil {
		if addr, ok := w.listener.Addr().(*net.TCPAddr); ok {
			return addr.Port
		}
	}
	return w.Port
}

func (w *WebTallyServer) SnapshotClients() []protocols.WebClientInfo {
	w.clientsMu.RLock()
	defer w.clientsMu.RUnlock()
	out := make([]protocols.WebClientInfo, 0, len(w.clients))
	for _, c := range w.clients {
		out = append(out, protocols.WebClientInfo{
			SID:    c.sid,
			CamIdx: c.camIdx,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SID < out[j].SID })
	return out
}

func (w *WebTallyServer) Start(port int) error {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return nil
	}
	if port >= 0 {
		if port == 0 {
			w.Port = 0
		} else {
			w.Port = port
		}
	}

	ln, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", w.Port))
	if err != nil {
		ln, err = net.Listen("tcp", fmt.Sprintf(":%d", w.Port))
		if err != nil {
			w.mu.Unlock()
			return err
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", w.handleIndex)
	mux.HandleFunc("/ws", w.handleWS)

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	w.listener = ln
	w.httpServer = srv
	w.running = true
	w.mu.Unlock()

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		err := srv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			w.mu.Lock()
			w.running = false
			w.mu.Unlock()
		}
	}()
	return nil
}

func (w *WebTallyServer) Stop(ctx context.Context) error {
	w.mu.Lock()
	if !w.running {
		w.mu.Unlock()
		return nil
	}
	w.running = false
	srv := w.httpServer
	ln := w.listener
	w.httpServer = nil
	w.listener = nil
	w.mu.Unlock()

	// Explicitly close every active WebSocket so http.Server.Shutdown does not block on hijacked connections.
	w.clientsMu.Lock()
	toClose := make([]*wsClient, 0, len(w.clients))
	for id, cl := range w.clients {
		toClose = append(toClose, cl)
		delete(w.clients, id)
	}
	w.clientsMu.Unlock()

	for _, cl := range toClose {
		cl.closeGraceful()
	}

	var shutErr error
	if srv != nil {
		shutErr = srv.Shutdown(ctx)
	}
	if ln != nil {
		_ = ln.Close()
	}

	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		if w.OnClientUpdate != nil {
			w.OnClientUpdate()
		}
		return shutErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *WebTallyServer) BroadcastBulk(items []protocols.TallyItem) {
	if !w.IsRunning() || len(items) == 0 {
		return
	}
	type wsItem struct {
		Index int    `json:"index"`
		Flag  uint8  `json:"flag"`
		Label string `json:"label"`
	}
	updates := make([]wsItem, len(items))
	for i, it := range items {
		updates[i] = wsItem{
			Index: it.Index,
			Flag:  it.Flag,
			Label: it.Label,
		}
	}
	payload := map[string]any{
		"type":    "tally_bulk_update",
		"updates": updates,
	}

	w.clientsMu.RLock()
	targets := make([]*wsClient, 0, len(w.clients))
	for _, cl := range w.clients {
		targets = append(targets, cl)
	}
	w.clientsMu.RUnlock()

	for _, cl := range targets {
		_ = cl.writeJSON(payload)
	}
}

func (w *WebTallyServer) ForceClientCam(sid string, camIdx int) {
	if camIdx < 0 || camIdx >= 41 {
		return
	}
	w.clientsMu.Lock()
	cl := w.clients[sid]
	if cl != nil {
		cl.camIdx = camIdx
	}
	w.clientsMu.Unlock()

	if cl == nil {
		return
	}
	_ = cl.writeJSON(map[string]any{
		"type":  "force_cam",
		"index": camIdx,
	})
	w.sendCamStateToClient(cl, camIdx)
	if w.OnClientUpdate != nil {
		w.OnClientUpdate()
	}
}

func (w *WebTallyServer) sendCamStateToClient(cl *wsClient, camIdx int) {
	if w.GetSnapshot == nil {
		return
	}
	items := w.GetSnapshot()
	if camIdx >= 0 && camIdx < len(items) {
		it := items[camIdx]
		_ = cl.writeJSON(map[string]any{
			"type":  "tally_update",
			"index": it.Index,
			"flag":  it.Flag,
			"label": it.Label,
		})
	}
}

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 2048,
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

func (w *WebTallyServer) handleWS(rw http.ResponseWriter, req *http.Request) {
	if !w.IsRunning() {
		http.Error(rw, "server stopping", http.StatusServiceUnavailable)
		return
	}
	conn, err := wsUpgrader.Upgrade(rw, req, nil)
	if err != nil {
		return
	}

	sid := fmt.Sprintf("ws%04d", w.seq.Add(1))
	cl := &wsClient{
		sid:    sid,
		camIdx: 0,
		conn:   conn,
	}

	w.clientsMu.Lock()
	w.clients[sid] = cl
	w.clientsMu.Unlock()

	if w.OnClientUpdate != nil {
		w.OnClientUpdate()
	}

	_ = cl.writeJSON(map[string]any{
		"type": "welcome",
		"sid":  sid,
	})
	if w.GetSnapshot != nil {
		items := w.GetSnapshot()
		if len(items) > 0 {
			type wsItem struct {
				Index int    `json:"index"`
				Flag  uint8  `json:"flag"`
				Label string `json:"label"`
			}
			updates := make([]wsItem, len(items))
			for i, it := range items {
				updates[i] = wsItem{Index: it.Index, Flag: it.Flag, Label: it.Label}
			}
			_ = cl.writeJSON(map[string]any{
				"type":    "tally_bulk_update",
				"updates": updates,
			})
		}
	}

	defer func() {
		w.clientsMu.Lock()
		delete(w.clients, sid)
		w.clientsMu.Unlock()
		_ = conn.Close()
		if w.OnClientUpdate != nil {
			w.OnClientUpdate()
		}
	}()

	for {
		_, msgBytes, rerr := conn.ReadMessage()
		if rerr != nil {
			return
		}
		var msg struct {
			Type  string `json:"type"`
			Index int    `json:"index"`
		}
		if json.Unmarshal(msgBytes, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "set_cam":
			if msg.Index >= 0 && msg.Index < 41 {
				w.clientsMu.Lock()
				cl.camIdx = msg.Index
				w.clientsMu.Unlock()
				if w.OnClientUpdate != nil {
					w.OnClientUpdate()
				}
				w.sendCamStateToClient(cl, msg.Index)
			}
		case "ping":
			_ = cl.writeJSON(map[string]any{"type": "pong"})
		}
	}
}

func (w *WebTallyServer) handleIndex(rw http.ResponseWriter, _ *http.Request) {
	sceneNames := make([]string, 41)
	for i := 0; i < 41; i++ {
		sceneNames[i] = fmt.Sprintf("Cam %d", i+1)
	}
	if w.GetSnapshot != nil {
		items := w.GetSnapshot()
		for i, it := range items {
			if i < 41 && it.Label != "" {
				sceneNames[i] = it.Label
			}
		}
	}
	scenesJSON, _ := json.Marshal(sceneNames)

	type opt struct {
		Val   int
		Num   int
		Label string
	}
	opts := make([]opt, 41)
	for i := 0; i < 41; i++ {
		opts[i] = opt{Val: i, Num: i + 1, Label: sceneNames[i]}
	}

	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-store")
	_ = mobileTallyTmpl.Execute(rw, struct {
		Options    []opt
		ScenesJSON template.JS
	}{
		Options:    opts,
		ScenesJSON: template.JS(scenesJSON),
	})
}

var mobileTallyTmpl = template.Must(template.New("webtally").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>Web Tally Light</title>
  <meta name="viewport" content="width=device-width, initial-scale=1.0, maximum-scale=1.0, user-scalable=no, viewport-fit=cover">
  <style>
    * { box-sizing: border-box; -webkit-tap-highlight-color: transparent; }
    body { margin: 0; padding: 0; background: #09090b; color: #f4f4f5; font-family: system-ui, -apple-system, 'Segoe UI', sans-serif; overflow: hidden; height: 100vh; width: 100vw; }
    #tally { width: 100%; height: 100%; display: flex; flex-direction: column; align-items: center; justify-content: center; transition: background 0.16s cubic-bezier(0.4, 0, 0.2, 1); position: relative; will-change: background; }
    #cam-badge {
      position: absolute;
      top: calc(18px + env(safe-area-inset-top, 0px));
      padding: 8px 18px;
      border-radius: 999px;
      background: rgba(9, 9, 11, 0.55);
      backdrop-filter: blur(8px);
      border: 1px solid rgba(255, 255, 255, 0.2);
      font-size: 16px;
      font-weight: 800;
      letter-spacing: 1px;
      text-transform: uppercase;
      pointer-events: none;
      max-width: 85vw;
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
    }
    #status { font-size: 14vw; font-weight: 900; text-transform: uppercase; letter-spacing: 5px; text-shadow: 0 5px 25px rgba(0,0,0,0.8); pointer-events: none; }
    .prog { background: #dc2626 !important; box-shadow: inset 0 0 100px rgba(0,0,0,0.45); }
    .prev { background: #16a34a !important; color: #fff !important; box-shadow: inset 0 0 100px rgba(0,0,0,0.45); }
    .att  { background: #1d4ed8 !important; box-shadow: inset 0 0 100px rgba(0,0,0,0.45); }
    .off  { background: #09090b !important; }
    #toggle-config-btn {
      position: absolute;
      bottom: calc(20px + env(safe-area-inset-bottom, 0px));
      right: 20px;
      width: 56px;
      height: 56px;
      border-radius: 50%;
      background: rgba(255, 255, 255, 0.14);
      backdrop-filter: blur(10px);
      border: 1px solid rgba(255, 255, 255, 0.25);
      color: #f4f4f5;
      font-size: 24px;
      cursor: pointer;
      display: flex;
      align-items: center;
      justify-content: center;
      z-index: 100;
      box-shadow: 0 8px 32px rgba(0, 0, 0, 0.35);
      transition: transform 0.25s cubic-bezier(0.4, 0, 0.2, 1), background 0.2s;
      outline: none;
    }
    #toggle-config-btn.open { transform: scale(1.08) rotate(90deg); background: rgba(255, 255, 255, 0.26); }
    #config-panel {
      position: absolute;
      bottom: calc(90px + env(safe-area-inset-bottom, 0px));
      right: 20px;
      background: rgba(18, 18, 20, 0.95);
      backdrop-filter: blur(15px);
      border: 1px solid rgba(255, 255, 255, 0.14);
      padding: 22px;
      border-radius: 22px;
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 10px;
      box-shadow: 0 20px 40px rgba(0, 0, 0, 0.55);
      z-index: 99;
      opacity: 0;
      pointer-events: none;
      transform: scale(0.92) translateY(18px);
      transform-origin: bottom right;
      transition: opacity 0.22s ease, transform 0.24s cubic-bezier(0.34, 1.56, 0.64, 1);
      width: 290px;
    }
    #config-panel.visible { opacity: 1; pointer-events: auto; transform: scale(1) translateY(0); }
    #cam-info { font-size: 19px; font-weight: 800; color: #f4f4f5; text-align: center; }
    #socket-status { font-size: 11px; font-weight: 700; font-family: ui-monospace, monospace; text-align: center; }
    #wakelock-status { font-size: 10px; color: #a1a1aa; font-family: ui-monospace, monospace; }
    .divider { width: 100%; height: 1px; background: rgba(255, 255, 255, 0.12); margin: 2px 0; }
    select {
      background: #18181b;
      color: #f4f4f5;
      border: 1px solid #3f3f46;
      padding: 11px 14px;
      font-size: 15px;
      border-radius: 12px;
      outline: none;
      width: 100%;
      text-align-last: center;
    }
    .btn-sync {
      background: #f4f4f5;
      color: #09090b;
      border: none;
      padding: 11px 14px;
      border-radius: 12px;
      font-size: 13px;
      font-weight: 700;
      cursor: pointer;
      width: 100%;
    }
    .btn-fs {
      background: #27272a;
      color: #f4f4f5;
      border: 1px solid #3f3f46;
      padding: 10px 14px;
      border-radius: 12px;
      font-size: 12px;
      font-weight: 600;
      cursor: pointer;
      width: 100%;
    }
    .hint { font-size: 10px; color: #71717a; text-transform: uppercase; letter-spacing: 1px; }
    @media (max-width: 480px) {
      #config-panel { right: 15px; left: 15px; width: auto; bottom: calc(120px + env(safe-area-inset-bottom, 0px)); transform-origin: bottom center; }
      #toggle-config-btn { left: 50%; right: auto; margin-left: -28px; bottom: calc(48px + env(safe-area-inset-bottom, 0px)); }
    }
  </style>
</head>
<body>
  <div id="tally" class="off">
    <div id="cam-badge">CAM 1</div>
    <div id="status">OFF</div>
    <button id="toggle-config-btn" onclick="toggleConfig()">⚙️</button>
    <div id="config-panel">
      <div id="cam-info">CAM 1</div>
      <div id="socket-status">CONNECTING...</div>
      <div id="wakelock-status">WAKE LOCK: PENDING</div>
      <div class="divider"></div>
      <select id="cam-num" onchange="updateCam()">
        {{range .Options}}<option value="{{.Val}}">CAM {{.Num}} — {{.Label}}</option>{{end}}
      </select>
      <button class="btn-sync" onclick="forceSync()">FORCE RE-SYNC</button>
      <button class="btn-fs" onclick="toggleFullscreen()">⛶ FULLSCREEN</button>
      <div class="hint">Tally Server Pro • Native WS</div>
    </div>
  </div>
  <script>
    var sceneNames = {{.ScenesJSON}};
    var wakeLock = null;
    var ws = null;
    var retryMs = 500;
    var camIdx = parseInt(localStorage.getItem('web_tally_cam') || '0', 10);
    if (isNaN(camIdx) || camIdx < 0 || camIdx > 40) camIdx = 0;

    async function requestWakeLock() {
      var wlEl = document.getElementById('wakelock-status');
      if (!('wakeLock' in navigator)) { wlEl.innerText = 'WAKE LOCK: UNSUPPORTED'; return; }
      try {
        wakeLock = await navigator.wakeLock.request('screen');
        wlEl.innerText = 'WAKE LOCK: ACTIVE';
        wlEl.style.color = '#4ade80';
        wakeLock.addEventListener('release', function () {
          wlEl.innerText = 'WAKE LOCK: RELEASED';
          wlEl.style.color = '#fbbf24';
        });
      } catch (e) {
        wlEl.innerText = 'WAKE LOCK: TAP SCREEN';
        wlEl.style.color = '#a1a1aa';
      }
    }
    document.addEventListener('visibilitychange', function () {
      if (document.visibilityState === 'visible') requestWakeLock();
    });
    document.addEventListener('click', function () { if (!wakeLock) requestWakeLock(); }, { passive: true });
    requestWakeLock();

    function toggleFullscreen() {
      var doc = document.documentElement;
      if (!document.fullscreenElement && !document.webkitFullscreenElement) {
        if (doc.requestFullscreen) doc.requestFullscreen().catch(function () {});
        else if (doc.webkitRequestFullscreen) doc.webkitRequestFullscreen();
      } else {
        if (document.exitFullscreen) document.exitFullscreen().catch(function () {});
        else if (document.webkitExitFullscreen) document.webkitExitFullscreen();
      }
    }

    function toggleConfig() {
      var panel = document.getElementById('config-panel');
      var btn = document.getElementById('toggle-config-btn');
      var open = panel.classList.toggle('visible');
      btn.classList.toggle('open', open);
      btn.innerText = open ? '✕' : '⚙️';
    }

    function refreshCamLabels() {
      var lbl = (sceneNames && sceneNames[camIdx]) ? sceneNames[camIdx] : ('Cam ' + (camIdx + 1));
      var txt = 'CAM ' + (camIdx + 1) + ' • ' + lbl;
      document.getElementById('cam-info').innerText = txt;
      document.getElementById('cam-badge').innerText = txt;
    }
    document.getElementById('cam-num').value = camIdx;
    refreshCamLabels();

    function sendMsg(obj) {
      if (ws && ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify(obj));
      }
    }

    function updateCam() {
      camIdx = parseInt(document.getElementById('cam-num').value, 10);
      refreshCamLabels();
      localStorage.setItem('web_tally_cam', camIdx);
      sendMsg({ type: 'set_cam', index: camIdx });
    }

    function forceSync() {
      document.getElementById('socket-status').innerText = 'FORCE SYNCING...';
      sendMsg({ type: 'set_cam', index: camIdx });
      requestWakeLock();
    }

    function applyUpdate(flag) {
      var el = document.getElementById('tally');
      var st = document.getElementById('status');
      el.className = '';
      el.style.background = '';
      if (flag & 0x40) {
        var r = (flag & 0x04) ? 255 : 0;
        var g = (flag & 0x08) ? 255 : 0;
        var b = (flag & 0x10) ? 255 : 0;
        if (r || g || b) {
          el.style.background = 'rgb(' + r + ',' + g + ',' + b + ')';
          st.innerText = (r ? 'R' : '') + (g ? 'G' : '') + (b ? 'B' : '');
          return;
        }
      }
      if (flag & 0x01) { el.classList.add('prog'); st.innerText = 'PROGRAM'; }
      else if (flag & 0x02) { el.classList.add('prev'); st.innerText = 'PREVIEW'; }
      else if (flag & 0x20) { el.classList.add('att'); st.innerText = 'ATTENTION'; }
      else { el.classList.add('off'); st.innerText = 'OFF'; }
    }

    function connectWS() {
      var proto = (window.location.protocol === 'https:') ? 'wss://' : 'ws://';
      ws = new WebSocket(proto + window.location.host + '/ws');
      ws.onopen = function () {
        retryMs = 500;
        sendMsg({ type: 'set_cam', index: camIdx });
      };
      ws.onmessage = function (evt) {
        var msg;
        try { msg = JSON.parse(evt.data); } catch (e) { return; }
        if (msg.type === 'welcome') {
          var stEl = document.getElementById('socket-status');
          stEl.innerText = 'ONLINE (' + msg.sid + ')';
          stEl.style.color = '#4ade80';
        } else if (msg.type === 'tally_update') {
          if (typeof msg.index === 'number' && msg.label) sceneNames[msg.index] = msg.label;
          if (msg.index === camIdx) { refreshCamLabels(); applyUpdate(msg.flag); }
        } else if (msg.type === 'tally_bulk_update' && Array.isArray(msg.updates)) {
          msg.updates.forEach(function (item) {
            if (typeof item.index === 'number' && item.label) {
              sceneNames[item.index] = item.label;
              var opt = document.querySelector('#cam-num option[value="' + item.index + '"]');
              if (opt) opt.text = 'CAM ' + (item.index + 1) + ' — ' + item.label;
            }
            if (item.index === camIdx) { refreshCamLabels(); applyUpdate(item.flag); }
          });
        } else if (msg.type === 'force_cam') {
          camIdx = parseInt(msg.index, 10);
          document.getElementById('cam-num').value = camIdx;
          localStorage.setItem('web_tally_cam', camIdx);
          refreshCamLabels();
        }
      };
      ws.onclose = function () {
        var stEl = document.getElementById('socket-status');
        stEl.innerText = 'RECONNECTING...';
        stEl.style.color = '#fbbf24';
        setTimeout(connectWS, retryMs);
        retryMs = Math.min(retryMs * 2, 5000);
      };
      ws.onerror = function () {
        try { ws.close(); } catch (e) {}
      };
    }
    setInterval(function () { sendMsg({ type: 'ping' }); }, 5000);
    connectWS();
  </script>
</body>
</html>`))
