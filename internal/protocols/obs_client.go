package protocols

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const obsEventSubsAll = 2047 // General|Config|Scenes|Inputs|Transitions|Filters|Outputs|SceneItems|MediaInputs|Vendors|Ui

// ObsTallyClient connects to OBS Studio via OBS WebSocket 5.x (TCP 4455).
type ObsTallyClient struct {
	Host             string
	Port             int
	Password         string
	GetMapping       func() map[int]string
	OnTallyUpdate    func(flags []uint8)
	GetMatchTypeFunc func() string

	mu        sync.Mutex
	running   bool
	connected atomic.Bool
	cancel    context.CancelFunc
	conn      *websocket.Conn
	writeMu   sync.Mutex
	wg        sync.WaitGroup

	pendingMu sync.Mutex
	pending   map[string]chan obsResponse
	reqSeq    atomic.Uint64

	stateMu        sync.Mutex
	currentProgram string
	currentPreview string
	progInputs     []string
	prevInputs     []string
	lastFlags      []uint8
}

type obsMessage struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
}

type obsHelloData struct {
	RPCVersion     int `json:"rpcVersion"`
	Authentication *struct {
		Challenge string `json:"challenge"`
		Salt      string `json:"salt"`
	} `json:"authentication"`
}

type obsResponse struct {
	RequestType   string          `json:"requestType"`
	RequestID     string          `json:"requestId"`
	RequestStatus struct {
		Result  bool   `json:"result"`
		Code    int    `json:"code"`
		Comment string `json:"comment"`
	} `json:"requestStatus"`
	ResponseData json.RawMessage `json:"responseData"`
}

type obsEvent struct {
	EventType string          `json:"eventType"`
	EventData json.RawMessage `json:"eventData"`
}

type obsSceneItem struct {
	SceneItemEnabled bool   `json:"sceneItemEnabled"`
	SourceName       string `json:"sourceName"`
	IsGroup          bool   `json:"isGroup"`
	SourceType       string `json:"sourceType"`
}

func NewObsTallyClient(host string, port int, password string, getMapping func() map[int]string, onTallyUpdate func([]uint8), getMatchType func() string) *ObsTallyClient {
	if port <= 0 {
		port = 4455
	}
	return &ObsTallyClient{
		Host:             host,
		Port:             port,
		Password:         password,
		GetMapping:       getMapping,
		OnTallyUpdate:    onTallyUpdate,
		GetMatchTypeFunc: getMatchType,
		pending:          make(map[string]chan obsResponse),
	}
}

func (o *ObsTallyClient) Name() string      { return "OBS Integration" }
func (o *ObsTallyClient) IsConnected() bool { return o.connected.Load() }

func (o *ObsTallyClient) IsRunning() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.running
}

func (o *ObsTallyClient) Start() {
	o.mu.Lock()
	if o.running {
		o.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	o.cancel = cancel
	o.running = true
	o.connected.Store(false)
	o.stateMu.Lock()
	o.lastFlags = nil
	o.currentProgram = ""
	o.currentPreview = ""
	o.progInputs = nil
	o.prevInputs = nil
	o.stateMu.Unlock()
	o.mu.Unlock()

	o.wg.Add(1)
	go o.runLoop(ctx)
}

func (o *ObsTallyClient) Stop(ctx context.Context) error {
	o.mu.Lock()
	if !o.running {
		o.mu.Unlock()
		return nil
	}
	o.running = false
	o.connected.Store(false)
	cancel := o.cancel
	conn := o.conn
	o.cancel = nil
	o.conn = nil
	o.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}

	done := make(chan struct{})
	go func() {
		o.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func computeOBSAuth(password, salt, challenge string) string {
	h1 := sha256.Sum256([]byte(password + salt))
	secret := base64.StdEncoding.EncodeToString(h1[:])
	h2 := sha256.Sum256([]byte(secret + challenge))
	return base64.StdEncoding.EncodeToString(h2[:])
}

func (o *ObsTallyClient) sendJSON(conn *websocket.Conn, payload any) error {
	o.writeMu.Lock()
	defer o.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	return conn.WriteJSON(payload)
}

func (o *ObsTallyClient) callRequest(ctx context.Context, conn *websocket.Conn, reqType string, reqData any) (json.RawMessage, error) {
	id := fmt.Sprintf("r-%d", o.reqSeq.Add(1))
	ch := make(chan obsResponse, 1)

	o.pendingMu.Lock()
	o.pending[id] = ch
	o.pendingMu.Unlock()

	defer func() {
		o.pendingMu.Lock()
		delete(o.pending, id)
		o.pendingMu.Unlock()
	}()

	d := map[string]any{
		"requestType": reqType,
		"requestId":   id,
	}
	if reqData != nil {
		d["requestData"] = reqData
	}
	if err := o.sendJSON(conn, map[string]any{"op": 6, "d": d}); err != nil {
		return nil, err
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, errors.New("connection closed")
		}
		if !resp.RequestStatus.Result {
			return nil, fmt.Errorf("obs request %s failed (%d): %s", reqType, resp.RequestStatus.Code, resp.RequestStatus.Comment)
		}
		return resp.ResponseData, nil
	case <-time.After(4 * time.Second):
		return nil, fmt.Errorf("obs request %s timeout", reqType)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (o *ObsTallyClient) getVisibleInputs(ctx context.Context, conn *websocket.Conn, sceneName string, depth int) []string {
	if sceneName == "" || depth > 5 {
		return nil
	}
	raw, err := o.callRequest(ctx, conn, "GetSceneItemList", map[string]any{"sceneName": sceneName})
	if err != nil {
		return nil
	}
	var parsed struct {
		SceneItems []obsSceneItem `json:"sceneItems"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	var inputs []string
	for _, item := range parsed.SceneItems {
		if !item.SceneItemEnabled || item.SourceName == "" {
			continue
		}
		if item.IsGroup {
			gRaw, gErr := o.callRequest(ctx, conn, "GetGroupSceneItemList", map[string]any{"sceneName": item.SourceName})
			if gErr == nil {
				var gParsed struct {
					SceneItems []obsSceneItem `json:"sceneItems"`
				}
				if json.Unmarshal(gRaw, &gParsed) == nil {
					for _, gi := range gParsed.SceneItems {
						if gi.SceneItemEnabled && gi.SourceName != "" {
							inputs = append(inputs, gi.SourceName)
						}
					}
				}
			}
		} else if item.SourceType == "OBS_SOURCE_TYPE_SCENE" {
			inputs = append(inputs, o.getVisibleInputs(ctx, conn, item.SourceName, depth+1)...)
		} else {
			inputs = append(inputs, item.SourceName)
		}
	}
	return inputs
}

func (o *ObsTallyClient) syncScenes(ctx context.Context, conn *websocket.Conn) {
	var pgm, pvw string
	var pgmIn, pvwIn []string

	if raw, err := o.callRequest(ctx, conn, "GetCurrentProgramScene", nil); err == nil {
		var r struct {
			CurrentProgramSceneName string `json:"currentProgramSceneName"`
			SceneName               string `json:"sceneName"`
		}
		if json.Unmarshal(raw, &r) == nil {
			pgm = r.CurrentProgramSceneName
			if pgm == "" {
				pgm = r.SceneName
			}
			pgmIn = o.getVisibleInputs(ctx, conn, pgm, 0)
		}
	}

	if raw, err := o.callRequest(ctx, conn, "GetCurrentPreviewScene", nil); err == nil {
		var r struct {
			CurrentPreviewSceneName string `json:"currentPreviewSceneName"`
			SceneName               string `json:"sceneName"`
		}
		if json.Unmarshal(raw, &r) == nil {
			pvw = r.CurrentPreviewSceneName
			if pvw == "" {
				pvw = r.SceneName
			}
			pvwIn = o.getVisibleInputs(ctx, conn, pvw, 0)
		}
	}

	o.stateMu.Lock()
	o.currentProgram = pgm
	o.currentPreview = pvw
	o.progInputs = pgmIn
	o.prevInputs = pvwIn
	o.stateMu.Unlock()
}

func (o *ObsTallyClient) updateTally() {
	o.stateMu.Lock()
	pgm := strings.ToLower(o.currentProgram)
	pvw := strings.ToLower(o.currentPreview)
	progIn := make([]string, len(o.progInputs))
	for i, s := range o.progInputs {
		progIn[i] = strings.ToLower(s)
	}
	prevIn := make([]string, len(o.prevInputs))
	for i, s := range o.prevInputs {
		prevIn[i] = strings.ToLower(s)
	}
	o.stateMu.Unlock()

	mapping := map[int]string{}
	if o.GetMapping != nil {
		mapping = o.GetMapping()
	}
	matchType := "Auto"
	if o.GetMatchTypeFunc != nil {
		matchType = o.GetMatchTypeFunc()
	}

	contains := func(list []string, target string) bool {
		for _, v := range list {
			if v == target {
				return true
			}
		}
		return false
	}

	flags := make([]uint8, 41)
	for i := 0; i < 41; i++ {
		target := strings.ToLower(strings.TrimSpace(mapping[i]))
		if target == "" {
			continue
		}
		switch matchType {
		case "Cenas", "Scenes":
			if target == pgm {
				flags[i] = 1
			} else if target == pvw {
				flags[i] = 2
			}
		case "Video Source", "Video Sources":
			if contains(progIn, target) || contains(prevIn, target) {
				flags[i] = 1
			}
		default: // Auto / Automatico
			if target == pgm || contains(progIn, target) {
				flags[i] = 1
			} else if target == pvw || contains(prevIn, target) {
				flags[i] = 2
			}
		}
	}

	o.stateMu.Lock()
	changed := !bytes.Equal(flags, o.lastFlags)
	if changed {
		o.lastFlags = flags
	}
	o.stateMu.Unlock()

	if changed && o.OnTallyUpdate != nil {
		o.OnTallyUpdate(flags)
	}
}

func (o *ObsTallyClient) runLoop(ctx context.Context) {
	defer o.wg.Done()

	retryDelay := 5 * time.Second
	const maxDelay = 30 * time.Second

	for {
		if ctx.Err() != nil {
			return
		}

		wsURL := (&url.URL{
			Scheme: "ws",
			Host:   fmt.Sprintf("%s:%d", o.Host, o.Port),
		}).String()

		dialer := websocket.Dialer{HandshakeTimeout: 4 * time.Second}
		conn, _, err := dialer.DialContext(ctx, wsURL, nil)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(retryDelay):
			}
			retryDelay *= 2
			if retryDelay > maxDelay {
				retryDelay = maxDelay
			}
			continue
		}

		o.mu.Lock()
		if !o.running {
			o.mu.Unlock()
			_ = conn.Close()
			return
		}
		o.conn = conn
		o.mu.Unlock()

		// Read Op 0 (Hello)
		var helloMsg obsMessage
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if err := conn.ReadJSON(&helloMsg); err != nil || helloMsg.Op != 0 {
			_ = conn.Close()
			continue
		}
		_ = conn.SetReadDeadline(time.Time{})

		var helloData obsHelloData
		if err := json.Unmarshal(helloMsg.D, &helloData); err != nil {
			_ = conn.Close()
			continue
		}

		identifyD := map[string]any{
			"rpcVersion":         1,
			"eventSubscriptions": obsEventSubsAll,
		}
		if helloData.Authentication != nil {
			identifyD["authentication"] = computeOBSAuth(o.Password, helloData.Authentication.Salt, helloData.Authentication.Challenge)
		}
		if err := o.sendJSON(conn, map[string]any{"op": 1, "d": identifyD}); err != nil {
			_ = conn.Close()
			continue
		}

		// Read Op 2 (Identified)
		var identMsg obsMessage
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if err := conn.ReadJSON(&identMsg); err != nil || identMsg.Op != 2 {
			_ = conn.Close()
			select {
			case <-ctx.Done():
				return
			case <-time.After(retryDelay):
			}
			continue
		}
		_ = conn.SetReadDeadline(time.Time{})

		sessionCtx, sessionCancel := context.WithCancel(ctx)
		eventCh := make(chan obsEvent, 64)
		readErrCh := make(chan error, 1)

		// Reader goroutine for events (Op 5) and request responses (Op 7)
		go func() {
			defer close(readErrCh)
			for {
				var msg obsMessage
				if rerr := conn.ReadJSON(&msg); rerr != nil {
					readErrCh <- rerr
					return
				}
				switch msg.Op {
				case 7:
					var resp obsResponse
					if json.Unmarshal(msg.D, &resp) == nil {
						o.pendingMu.Lock()
						ch := o.pending[resp.RequestID]
						o.pendingMu.Unlock()
						if ch != nil {
							select {
							case ch <- resp:
							default:
							}
						}
					}
				case 5:
					var ev obsEvent
					if json.Unmarshal(msg.D, &ev) == nil {
						select {
						case eventCh <- ev:
						case <-sessionCtx.Done():
							return
						}
					}
				}
			}
		}()

		o.syncScenes(sessionCtx, conn)
		o.connected.Store(true)
		retryDelay = 5 * time.Second
		o.updateTally()

		pollTicker := time.NewTicker(3 * time.Second)
		hbTicker := time.NewTicker(30 * time.Second)

	sessionLoop:
		for {
			select {
			case <-sessionCtx.Done():
				break sessionLoop
			case <-readErrCh:
				break sessionLoop
			case ev := <-eventCh:
				o.handleEvent(sessionCtx, conn, ev)
			case <-pollTicker.C:
				matchType := "Auto"
				if o.GetMatchTypeFunc != nil {
					matchType = o.GetMatchTypeFunc()
				}
				if matchType != "Cenas" && matchType != "Scenes" {
					o.stateMu.Lock()
					pgm := o.currentProgram
					pvw := o.currentPreview
					o.stateMu.Unlock()
					newPgmIn := o.getVisibleInputs(sessionCtx, conn, pgm, 0)
					newPvwIn := o.getVisibleInputs(sessionCtx, conn, pvw, 0)

					o.stateMu.Lock()
					changed := !slicesEqual(newPgmIn, o.progInputs) || !slicesEqual(newPvwIn, o.prevInputs)
					if changed {
						o.progInputs = newPgmIn
						o.prevInputs = newPvwIn
					}
					o.stateMu.Unlock()
					if changed {
						o.updateTally()
					}
				}
			case <-hbTicker.C:
				if _, herr := o.callRequest(sessionCtx, conn, "GetVersion", nil); herr != nil {
					break sessionLoop
				}
			}
		}

		pollTicker.Stop()
		hbTicker.Stop()
		sessionCancel()
		o.connected.Store(false)

		o.mu.Lock()
		if o.conn == conn {
			o.conn = nil
		}
		o.mu.Unlock()
		_ = conn.Close()

		// Clear pending channels
		o.pendingMu.Lock()
		for k, ch := range o.pending {
			close(ch)
			delete(o.pending, k)
		}
		o.pendingMu.Unlock()

		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay):
		}
	}
}

func (o *ObsTallyClient) handleEvent(ctx context.Context, conn *websocket.Conn, ev obsEvent) {
	switch ev.EventType {
	case "CurrentProgramSceneChanged":
		var d struct {
			SceneName string `json:"sceneName"`
		}
		if json.Unmarshal(ev.EventData, &d) == nil {
			in := o.getVisibleInputs(ctx, conn, d.SceneName, 0)
			o.stateMu.Lock()
			o.currentProgram = d.SceneName
			o.progInputs = in
			o.stateMu.Unlock()
			o.updateTally()
		}
	case "CurrentPreviewSceneChanged":
		var d struct {
			SceneName string `json:"sceneName"`
		}
		if json.Unmarshal(ev.EventData, &d) == nil {
			in := o.getVisibleInputs(ctx, conn, d.SceneName, 0)
			o.stateMu.Lock()
			o.currentPreview = d.SceneName
			o.prevInputs = in
			o.stateMu.Unlock()
			o.updateTally()
		}
	case "SceneItemEnableStateChanged":
		var d struct {
			SceneName string `json:"sceneName"`
		}
		if json.Unmarshal(ev.EventData, &d) == nil && d.SceneName != "" {
			o.stateMu.Lock()
			pgm := o.currentProgram
			pvw := o.currentPreview
			o.stateMu.Unlock()
			changed := false
			if strings.EqualFold(d.SceneName, pgm) {
				in := o.getVisibleInputs(ctx, conn, pgm, 0)
				o.stateMu.Lock()
				o.progInputs = in
				o.stateMu.Unlock()
				changed = true
			}
			if strings.EqualFold(d.SceneName, pvw) {
				in := o.getVisibleInputs(ctx, conn, pvw, 0)
				o.stateMu.Lock()
				o.prevInputs = in
				o.stateMu.Unlock()
				changed = true
			}
			if changed {
				o.updateTally()
			}
		}
	case "StudioModeStateChanged":
		var d struct {
			StudioModeEnabled bool `json:"studioModeEnabled"`
		}
		if json.Unmarshal(ev.EventData, &d) == nil {
			if !d.StudioModeEnabled {
				o.stateMu.Lock()
				o.currentPreview = ""
				o.prevInputs = nil
				o.stateMu.Unlock()
			} else {
				o.syncScenes(ctx, conn)
			}
			o.updateTally()
		}
	case "ExitStarted":
		o.connected.Store(false)
		o.stateMu.Lock()
		o.currentProgram = ""
		o.currentPreview = ""
		o.progInputs = nil
		o.prevInputs = nil
		o.stateMu.Unlock()
		o.updateTally()
	}
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
