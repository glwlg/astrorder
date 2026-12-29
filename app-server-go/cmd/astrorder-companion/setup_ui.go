package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

type setupServer struct {
	agent   *CompanionAgent
	onQuit  func()
	baseURL string
	srv     *http.Server
}

func startSetupServer(agent *CompanionAgent, onQuit func()) (*setupServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &setupServer{
		agent:   agent,
		onQuit:  onQuit,
		baseURL: "http://" + ln.Addr().String(),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/reconnect", s.handleReconnect)
	mux.HandleFunc("/api/test-audio", s.handleTestAudio)
	mux.HandleFunc("/api/open-server", s.handleOpenServer)
	mux.HandleFunc("/api/quit", s.handleQuit)

	s.srv = &http.Server{Handler: mux}
	go func() {
		_ = s.srv.Serve(ln)
	}()
	return s, nil
}

func (s *setupServer) URL() string {
	if s == nil {
		return ""
	}
	return s.baseURL
}

func (s *setupServer) Close() {
	if s == nil || s.srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.srv.Shutdown(ctx)
}

func (s *setupServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(s.agent.Snapshot())
}

func (s *setupServer) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PairingCode string `json:"pairing_code"`
		ServerURL   string `json:"server_url"`
		Token       string `json:"token"`
		DeviceName  string `json:"device_name"`
		Autostart   *bool  `json:"autostart"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeSetupJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式无效"})
		return
	}

	cur := s.agent.Config()
	if strings.TrimSpace(req.PairingCode) != "" {
		su, tok, nm, err := parsePairingCode(req.PairingCode)
		if err != nil {
			writeSetupJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		cur.ServerURL = su
		cur.Token = tok
		if nm != "" && strings.TrimSpace(req.DeviceName) == "" {
			cur.DeviceName = nm
		}
	}
	if strings.TrimSpace(req.ServerURL) != "" {
		norm := normalizeServerURL(req.ServerURL)
		if norm == "" {
			writeSetupJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "星序服务地址格式无效"})
			return
		}
		cur.ServerURL = norm
	}
	if strings.TrimSpace(req.Token) != "" {
		cur.Token = strings.TrimSpace(req.Token)
	}
	if strings.TrimSpace(req.DeviceName) != "" {
		cur.DeviceName = strings.TrimSpace(req.DeviceName)
	}
	if !cur.IsConfigured() {
		writeSetupJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请填写星序服务地址和访问令牌，或粘贴配对口令"})
		return
	}

	if req.Autostart != nil {
		if err := setAutostartEnabled(*req.Autostart); err != nil {
			writeSetupJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "设置开机自启失败：" + err.Error()})
			return
		}
	}

	if err := s.agent.ApplyConfig(cur, true); err != nil {
		writeSetupJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "保存配置失败：" + err.Error()})
		return
	}

	connErr := s.agent.WaitConnected(4 * time.Second)
	resp := map[string]any{
		"ok":     connErr == nil,
		"status": s.agent.Snapshot(),
	}
	if connErr != nil {
		resp["error"] = connErr.Error()
		writeSetupJSON(w, http.StatusBadGateway, resp)
		return
	}
	writeSetupJSON(w, http.StatusOK, resp)
}

func (s *setupServer) handleReconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	s.agent.TriggerReconnect()
	connErr := s.agent.WaitConnected(4 * time.Second)
	resp := map[string]any{"ok": connErr == nil, "status": s.agent.Snapshot()}
	if connErr != nil {
		resp["error"] = connErr.Error()
	}
	writeSetupJSON(w, http.StatusOK, resp)
}

func (s *setupServer) handleTestAudio(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Mode string `json:"mode"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	loopback := strings.EqualFold(strings.TrimSpace(req.Mode), "system")
	peak, captured, err := s.agent.SelfTestAudio(r.Context(), loopback)
	if err != nil {
		writeSetupJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return
	}
	writeSetupJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"peak_rms":       peak,
		"bytes_captured": captured,
		"message":        fmt.Sprintf("采音正常（1.5 秒采样 %d KB，峰值电平 %.3f）", captured/1024, peak),
	})
}

func (s *setupServer) handleOpenServer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	su := s.agent.Config().ServerURL
	if su == "" {
		writeSetupJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "尚未配置星序服务地址"})
		return
	}
	_ = openBrowserURL(su)
	writeSetupJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *setupServer) handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	writeSetupJSON(w, http.StatusOK, map[string]any{"ok": true})
	if s.onQuit != nil {
		go func() {
			time.Sleep(150 * time.Millisecond)
			s.onQuit()
		}()
	}
}

func writeSetupJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *setupServer) handleIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(setupPageHTML))
}

const setupPageHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>星序音频伴侣 · 连接与状态</title>
<style>
  :root {
    --bg: #f6f5f1;
    --surface: #ffffff;
    --border: #e4e1d8;
    --ink: #1f1f1d;
    --muted: #6c6a64;
    --accent: #3b5bdb;
    --green: #0f9d58;
    --red: #d93025;
    --amber: #d97706;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    font-family: "Segoe UI", "Microsoft YaHei UI", system-ui, -apple-system, sans-serif;
    background: var(--bg);
    color: var(--ink);
    padding: 28px 18px 48px;
  }
  .shell { max-width: 560px; margin: 0 auto; }
  .header { display: flex; align-items: center; justify-content: space-between; margin-bottom: 18px; }
  .title { font-size: 20px; font-weight: 700; margin: 0; }
  .sub { font-size: 13px; color: var(--muted); margin: 4px 0 0; }
  .card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 14px;
    padding: 18px 20px;
    margin-bottom: 14px;
    box-shadow: 0 2px 10px rgba(0,0,0,.03);
  }
  .status-row { display: flex; align-items: center; gap: 10px; }
  .dot { width: 11px; height: 11px; border-radius: 999px; background: #9ca3af; flex-shrink: 0; }
  .dot.connected { background: var(--green); box-shadow: 0 0 0 4px rgba(15,157,88,.16); }
  .dot.capturing { background: var(--red); box-shadow: 0 0 0 4px rgba(217,48,37,.2); animation: pulse 1.2s infinite; }
  .dot.connecting { background: var(--amber); }
  @keyframes pulse { 0%,100% { transform: scale(1); } 50% { transform: scale(1.22); } }
  .status-text { font-weight: 600; font-size: 15px; }
  .meter-wrap { height: 7px; background: #edeae2; border-radius: 99px; overflow: hidden; margin-top: 12px; }
  .meter-bar { height: 100%; width: 0%; background: linear-gradient(90deg, var(--green), var(--accent)); transition: width 90ms linear; }
  label { display: block; font-size: 13px; font-weight: 600; margin: 12px 0 6px; }
  input[type="text"], input[type="password"], textarea {
    width: 100%; padding: 9px 11px; border: 1px solid var(--border); border-radius: 9px;
    font-size: 13.5px; font-family: inherit; background: #fcfbf8; color: var(--ink);
  }
  input:focus, textarea:focus { outline: 2px solid rgba(59,91,219,.25); border-color: var(--accent); background: #fff; }
  .hint { font-size: 12px; color: var(--muted); margin-top: 4px; }
  .check-row { display: flex; align-items: center; gap: 8px; margin-top: 14px; font-size: 13.5px; cursor: pointer; }
  .actions { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 16px; }
  button {
    border: 1px solid var(--border); background: #fff; color: var(--ink);
    padding: 8px 14px; border-radius: 9px; font-size: 13.5px; font-weight: 600;
    cursor: pointer; transition: background .12s;
  }
  button:hover { background: #f3f1eb; }
  button.primary { background: var(--accent); border-color: var(--accent); color: #fff; }
  button.primary:hover { background: #2f4bc7; }
  button.danger { color: var(--red); }
  button:disabled { opacity: .55; cursor: not-allowed; }
  .msg { margin-top: 10px; font-size: 13px; min-height: 18px; }
  .msg.ok { color: var(--green); }
  .msg.err { color: var(--red); }
  .section-title { font-size: 14px; font-weight: 700; margin: 0 0 8px; }
</style>
</head>
<body>
<div class="shell">
  <div class="header">
    <div>
      <h1 class="title">星序音频伴侣</h1>
      <p class="sub">把本机麦克风与系统内录无损桥接到家里星序，RDP 中无需切屏即可遥控录音</p>
    </div>
  </div>

  <div class="card">
    <div class="status-row">
      <span id="dot" class="dot"></span>
      <span id="statusText" class="status-text">正在读取状态…</span>
    </div>
    <div id="statusSub" class="hint" style="margin-top:6px;"></div>
    <div class="meter-wrap"><div id="meterBar" class="meter-bar"></div></div>
    <div class="actions" style="margin-top:12px;">
      <button type="button" id="btnReconnect">立即重连</button>
      <button type="button" id="btnOpenServer">打开星序工作台</button>
      <button type="button" id="btnTestMic">测试本机麦克风</button>
      <button type="button" id="btnTestSys">测试系统内录</button>
    </div>
    <div id="testMsg" class="msg"></div>
  </div>

  <div class="card">
    <h2 class="section-title">连接配置</h2>
    <label for="pairingCode">一键配对口令（推荐）</label>
    <textarea id="pairingCode" rows="2" placeholder="在星序网页「会议录音 → 音频伴侣」里点复制配对口令，粘贴到此处即可自动填入地址和令牌"></textarea>

    <label for="serverUrl">星序服务地址</label>
    <input id="serverUrl" type="text" placeholder="例如 https://astrorder.example.com 或 http://192.168.1.10:30001" />

    <label for="token">访问令牌（Token）</label>
    <input id="token" type="password" placeholder="保持留空表示不修改已保存的令牌" />

    <label for="deviceName">设备名称（将显示在星序声源列表中）</label>
    <input id="deviceName" type="text" placeholder="例如 公司笔记本" />

    <label class="check-row" id="autostartRow">
      <input id="autostart" type="checkbox" />
      <span>Windows 开机自动启动（静默驻留托盘）</span>
    </label>

    <div class="actions">
      <button type="button" class="primary" id="btnSave">保存并连接</button>
      <button type="button" class="danger" id="btnQuit">退出伴侣</button>
    </div>
    <div id="saveMsg" class="msg"></div>
  </div>
</div>

<script>
const $ = (id) => document.getElementById(id);
let initialized = false;

function renderStatus(s) {
  const dot = $('dot');
  dot.className = 'dot';
  let label = '未配置连接';
  if (s.state === 'capturing') {
    dot.classList.add('capturing');
    const modeLabel = s.capture_mode === 'dual' ? '双轨（系统 + 麦克风）' : s.capture_mode === 'system' ? '系统声音内录' : '麦克风';
    label = '采音推流中 · ' + modeLabel;
  } else if (s.state === 'connected') {
    dot.classList.add('connected');
    label = '已连接待命中 · ' + (s.device_name || '本机');
  } else if (s.state === 'connecting') {
    dot.classList.add('connecting');
    label = '正在连接星序服务端…';
  } else if (s.state === 'error') {
    label = '连接中断（自动重连中）';
  }
  $('statusText').textContent = label;
  $('statusSub').textContent = s.last_error
    ? ('最近错误：' + s.last_error)
    : (s.server_url ? ('目标服务：' + s.server_url + ' · 设备 ID：' + s.device_id) : '请在下方粘贴配对口令或填写服务地址');
  const pct = Math.min(100, Math.round((s.rms || 0) * 420));
  $('meterBar').style.width = pct + '%';
  $('btnOpenServer').disabled = !s.server_url;
  $('btnTestSys').style.display = s.system_audio_supported ? '' : 'none';
  $('autostartRow').style.display = s.autostart_available ? 'flex' : 'none';

  if (!initialized) {
    initialized = true;
    $('serverUrl').value = s.server_url || '';
    $('deviceName').value = s.device_name || '';
    $('autostart').checked = !!s.autostart_enabled;
    if (s.has_token) {
      $('token').placeholder = '已保存访问令牌（留空保持不变）';
    }
  }
}

async function poll() {
  try {
    const res = await fetch('/api/status');
    if (res.ok) renderStatus(await res.json());
  } catch {}
}

$('btnSave').onclick = async () => {
  const msg = $('saveMsg');
  msg.className = 'msg';
  msg.textContent = '正在保存并测试连接…';
  $('btnSave').disabled = true;
  try {
    const res = await fetch('/api/config', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        pairing_code: $('pairingCode').value.trim(),
        server_url: $('serverUrl').value.trim(),
        token: $('token').value.trim(),
        device_name: $('deviceName').value.trim(),
        autostart: $('autostart').checked,
      }),
    });
    const data = await res.json();
    if (data.status) {
      initialized = false;
      renderStatus(data.status);
    }
    if (data.ok) {
      $('pairingCode').value = '';
      $('token').value = '';
      msg.className = 'msg ok';
      msg.textContent = '已连接成功！现在可以直接回到家里台式机 RDP 中的星序，选择本机作为声源开始录音。';
    } else {
      msg.className = 'msg err';
      msg.textContent = data.error || '连接失败';
    }
  } catch (e) {
    msg.className = 'msg err';
    msg.textContent = '保存失败：' + e.message;
  } finally {
    $('btnSave').disabled = false;
  }
};

$('btnReconnect').onclick = async () => {
  const msg = $('testMsg');
  msg.className = 'msg';
  msg.textContent = '正在重连…';
  const res = await fetch('/api/reconnect', { method: 'POST' });
  const data = await res.json();
  if (data.status) renderStatus(data.status);
  msg.className = data.ok ? 'msg ok' : 'msg err';
  msg.textContent = data.ok ? '重连成功' : (data.error || '重连失败');
};

$('btnOpenServer').onclick = () => fetch('/api/open-server', { method: 'POST' });

async function runAudioTest(mode) {
  const msg = $('testMsg');
  msg.className = 'msg';
  msg.textContent = mode === 'system' ? '正在采集 1.5 秒系统声音…' : '正在采集 1.5 秒麦克风声音，请随便说句话…';
  const res = await fetch('/api/test-audio', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ mode }),
  });
  const data = await res.json();
  msg.className = data.ok ? 'msg ok' : 'msg err';
  msg.textContent = data.ok ? data.message : ('自检失败：' + (data.error || '未知错误'));
}
$('btnTestMic').onclick = () => runAudioTest('mic');
$('btnTestSys').onclick = () => runAudioTest('system');

$('btnQuit').onclick = async () => {
  if (!confirm('确定要退出星序音频伴侣吗？退出后远端将无法使用本机麦克风录音。')) return;
  await fetch('/api/quit', { method: 'POST' });
  document.body.innerHTML = '<div class="shell"><div class="card"><h2>星序音频伴侣已退出</h2><p class="sub">你可以关闭此标签页。</p></div></div>';
};

poll();
setInterval(poll, 600);
</script>
</body>
</html>
`
