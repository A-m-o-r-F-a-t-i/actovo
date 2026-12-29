package bridge

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed goal_page.js
var goalPageScript string

const (
	goalIdle       = 5 * time.Minute
	goalPoll       = 10 * time.Second
	goalMaxGap     = 45 * time.Second
	goalMaxEntries = 8
)

type GoalStatus struct {
	Enabled bool   `json:"enabled"`
	Message string `json:"message"`
	Sent    int    `json:"sent"`
}

type goalTab struct {
	ID        string
	Type      string
	URL       string
	WebSocket string `json:"webSocketDebuggerUrl"`
}

type goalPage struct {
	State, Key, Receipt string
}

type goalSession struct {
	status               GoalStatus
	cancel               context.CancelFunc
	done                 chan struct{}
	binding              goalActivity
	tab                  goalTab
	last, quiet          time.Time
	activityKey, pageKey string
	awaiting             bool
}

// GoalMode 管理经用户明确绑定的任务和 ChatGPT 标签页，工作台关闭时结束观察。
type GoalMode struct {
	core     *CoreClient
	mu       sync.Mutex
	sessions map[string]*goalSession
}

func NewGoalMode(core *CoreClient) *GoalMode {
	return &GoalMode{core: core, sessions: make(map[string]*goalSession)}
}

func (g *GoalMode) Status(id string) GoalStatus {
	g.mu.Lock()
	defer g.mu.Unlock()
	if entry := g.sessions[id]; entry != nil {
		return entry.status
	}
	return GoalStatus{}
}

func (g *GoalMode) Start(ctx context.Context, id string, port int, pageURL string) (GoalStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	activity, err := g.core.goalActivity(ctx, id)
	if err != nil {
		return GoalStatus{}, err
	}
	tab, err := bindGoalTab(ctx, port, pageURL)
	if err != nil {
		return GoalStatus{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for key, session := range g.sessions {
		select {
		case <-session.done:
			delete(g.sessions, key)
		default:
			if key == id || session.tab.WebSocket == tab.WebSocket {
				return GoalStatus{}, fmt.Errorf("该对话或标签页已绑定目标模式")
			}
		}
	}
	if len(g.sessions) >= goalMaxEntries {
		return GoalStatus{}, fmt.Errorf("最多允许同时绑定 %d 个目标", goalMaxEntries)
	}
	runCtx, stop := context.WithCancel(context.Background())
	entry := &goalSession{status: GoalStatus{Enabled: true, Message: "已绑定，正在观察"},
		cancel: stop, done: make(chan struct{}), binding: activity, tab: tab}
	g.sessions[id] = entry
	go g.observe(runCtx, id, entry)
	return entry.status, nil
}

func (g *GoalMode) Stop(id string) {
	g.mu.Lock()
	entry := g.sessions[id]
	if entry != nil {
		entry.cancel()
	}
	g.mu.Unlock()
	if entry != nil {
		<-entry.done
	}
}

func (g *GoalMode) Close() {
	g.mu.Lock()
	var done []chan struct{}
	for _, entry := range g.sessions {
		entry.cancel()
		done = append(done, entry.done)
	}
	g.mu.Unlock()
	for _, ch := range done {
		<-ch
	}
}

func (g *GoalMode) observe(ctx context.Context, id string, entry *goalSession) {
	defer close(entry.done)
	defer entry.cancel()
	timer := time.NewTicker(goalPoll)
	defer timer.Stop()
	for {
		pollCtx, cancel := context.WithTimeout(ctx, 9*time.Second)
		err := g.poll(pollCtx, id, entry)
		cancel()
		if err != nil {
			g.mu.Lock()
			entry.status.Enabled = false
			entry.status.Message = err.Error()
			if ctx.Err() != nil {
				entry.status.Message = "目标模式已停止"
			}
			g.mu.Unlock()
			return
		}
		select {
		case <-ctx.Done():
		case <-timer.C:
			continue
		}
		g.mu.Lock()
		entry.status.Enabled, entry.status.Message = false, "目标模式已停止"
		g.mu.Unlock()
		return
	}
}

func (g *GoalMode) poll(ctx context.Context, id string, entry *goalSession) error {
	activity, err := g.core.goalActivity(ctx, id)
	if err != nil {
		return err
	}
	if activity.task != entry.binding.task || activity.thread != entry.binding.thread {
		return fmt.Errorf("对话的任务或分支已切换，请重新绑定")
	}
	browser, _, err := (&websocket.Dialer{HandshakeTimeout: 3 * time.Second}).DialContext(ctx, entry.tab.WebSocket, nil)
	if err != nil {
		return fmt.Errorf("目标标签页已断开，请重新绑定")
	}
	defer browser.Close()
	closeOnCancel := context.AfterFunc(ctx, func() { _ = browser.Close() })
	defer closeOnCancel()
	browser.SetReadLimit(1 << 20)
	page, err := evaluateGoalPage(browser, entry.tab.URL, "observe", "", "")
	if err != nil {
		return err
	}
	if page.State != "ready" && page.State != "busy" && page.State != "draft" {
		return fmt.Errorf("绑定页面当前无法安全续接：%s", page.State)
	}
	quiet, due := entry.observe(time.Now(), activity, page)
	g.mu.Lock()
	switch {
	case entry.awaiting:
		entry.status.Message = "续接已发送，等待任务进展"
	case activity.busy || page.State != "ready":
		entry.status.Message = "等待执行或用户输入结束"
	default:
		entry.status.Message = fmt.Sprintf("连续静默 %d / 300 秒", int(quiet.Seconds()))
	}
	g.mu.Unlock()
	if !due {
		return nil
	}
	latest, err := g.core.goalActivity(ctx, id)
	if err != nil {
		return err
	}
	if latest.task != activity.task || latest.thread != activity.thread {
		return fmt.Errorf("对话的任务或分支已切换，请重新绑定")
	}
	if latest.busy || latest.key != activity.key {
		entry.quiet = time.Now()
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	attempt := hex.EncodeToString(nonce)
	entry.awaiting = true
	prepared, err := evaluateGoalPage(browser, entry.tab.URL, "prepare", page.Key, attempt)
	if err == nil && prepared.State == "not_sent" {
		entry.awaiting = false
		entry.quiet = time.Now()
		return nil
	}
	if err != nil || prepared.State != "prepared" {
		return fmt.Errorf("续接输入未确认，请检查绑定页面")
	}
	submitted, err := evaluateGoalPage(browser, entry.tab.URL, "submit", page.Key, attempt)
	if err == nil && submitted.State == "dispatched" {
		for attemptCount := 0; attemptCount < 6; attemptCount++ {
			receipt, err := evaluateGoalPage(browser, entry.tab.URL, "receipt", page.Key, attempt)
			if err != nil {
				break
			}
			if receipt.State == "sent" && receipt.Receipt != "" {
				g.mu.Lock()
				entry.status.Sent++
				entry.status.Message = "续接已发送，等待任务进展"
				g.mu.Unlock()
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	return fmt.Errorf("续接发送结果未确认，请检查绑定页面")
}

func (s *goalSession) observe(now time.Time, activity goalActivity, page goalPage) (time.Duration, bool) {
	busy := activity.busy || page.State != "ready"
	changed := activity.key != s.activityKey
	if !s.last.IsZero() && changed {
		s.awaiting = false
	}
	if s.last.IsZero() || now.Sub(s.last) > goalMaxGap || changed || page.Key != s.pageKey || busy {
		s.quiet = now
	}
	s.last, s.activityKey, s.pageKey = now, activity.key, page.Key
	quiet := now.Sub(s.quiet)
	return quiet, quiet >= goalIdle && !busy && !s.awaiting
}

func bindGoalTab(ctx context.Context, port int, pageURL string) (goalTab, error) {
	page, err := url.Parse(strings.TrimSpace(pageURL))
	if port < 1 || port > 65535 || err != nil || page.Scheme != "https" || page.Host != "chatgpt.com" ||
		page.User != nil || !strings.HasPrefix(page.Path, "/c/") || strings.Count(page.Path, "/") != 2 || len(page.Path) <= 3 {
		return goalTab{}, fmt.Errorf("请输入本机调试端口及 ChatGPT 对话的 HTTPS 地址")
	}
	canonical := page.Scheme + "://" + page.Host + page.EscapedPath()
	host := "127.0.0.1:" + strconv.Itoa(port)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+"/json/list", nil)
	if err != nil {
		return goalTab{}, err
	}
	client := http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	res, err := client.Do(req)
	if err != nil {
		return goalTab{}, fmt.Errorf("无法连接本机 Chromium 调试端口")
	}
	defer res.Body.Close()
	var tabs []goalTab
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&tabs) != nil {
		return goalTab{}, fmt.Errorf("无法读取 Chromium 的调试标签页")
	}
	var bound goalTab
	for _, tab := range tabs {
		parsed, err := url.Parse(tab.URL)
		if err != nil || tab.Type != "page" || parsed.Scheme+"://"+parsed.Host+parsed.EscapedPath() != canonical {
			continue
		}
		socket, err := url.Parse(tab.WebSocket)
		if err != nil || socket.Scheme != "ws" || socket.Host != host || socket.User != nil ||
			tab.ID == "" || socket.Path != "/devtools/page/"+tab.ID || socket.RawQuery != "" || socket.Fragment != "" {
			return goalTab{}, fmt.Errorf("浏览器返回了无效的本机标签页地址")
		}
		if bound.ID != "" {
			return goalTab{}, fmt.Errorf("此对话已在多个标签页打开，请保留要绑定的标签页")
		}
		bound = tab
		bound.URL = canonical
	}
	if bound.ID == "" {
		return goalTab{}, fmt.Errorf("调试浏览器中找不到指定的 ChatGPT 对话")
	}
	return bound, nil
}

func evaluateGoalPage(browser *websocket.Conn, pageURL, action, key, nonce string) (goalPage, error) {
	args, err := json.Marshal(map[string]string{"action": action, "url": pageURL, "key": key,
		"nonce": nonce, "message": "当前任务尚未完成，请继续任务"})
	if err != nil {
		return goalPage{}, err
	}
	if err := browser.WriteJSON(map[string]any{"id": 1, "method": "Runtime.evaluate",
		"params": map[string]any{"expression": "(" + goalPageScript + ")(" + string(args) + ")", "returnByValue": true}}); err != nil {
		return goalPage{}, err
	}
	for {
		var response struct {
			ID     int
			Result struct {
				Exception json.RawMessage `json:"exceptionDetails"`
				Result    struct{ Value goalPage }
			}
		}
		if err := browser.ReadJSON(&response); err != nil {
			return goalPage{}, err
		}
		if response.ID == 1 {
			value := response.Result.Result.Value
			if response.Result.Exception != nil || value.State == "" {
				return goalPage{}, fmt.Errorf("无法确认绑定页面的状态")
			}
			return value, nil
		}
	}
}
