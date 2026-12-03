# $language = "Python3"
# $interface = "1.0"
# Astrorder Official SecureCRT Bridge Script (works with 100% genuine VanDyke SecureCRT).
# Note: For SecureCRT 8.x (Python 2.7), change the first line above from "Python3" to "Python".

import json
import os
import sys
import time

try:
    from urllib import request as urlrequest
    from urllib import parse as urlparse
    from urllib.error import HTTPError
except ImportError:
    import urllib2 as urlrequest  # type: ignore
    import urllib as urlparse  # type: ignore
    from urllib2 import HTTPError  # type: ignore

ASTR_PREFIX = "【星序】"


def _load_bridge_config():
    candidates = []
    env_dir = os.environ.get("ASTRORDER_DATA_DIR", "").strip()
    if env_dir:
        candidates.append(os.path.join(env_dir, "bastion-ssh", "bridge-token.json"))
    local_app = os.environ.get("LOCALAPPDATA", "").strip()
    if local_app:
        candidates.append(os.path.join(local_app, "Astrorder", "data", "bastion-ssh", "bridge-token.json"))

    token_path = ""
    for p in candidates:
        if os.path.isfile(p):
            token_path = p
            break
    if not token_path:
        raise RuntimeError("未找到星序桥接令牌文件 (bridge-token.json)，请确认星序已启动且「堡垒机 SSH 终端」插件已启用。")

    with open(token_path, "r") as f:
        data = json.load(f)
    server_url = str(data.get("server_url") or "").rstrip("/")
    token = str(data.get("token") or "")
    if not server_url or not token:
        raise RuntimeError("bridge-token.json 缺少 server_url 或 token，请重启星序服务后重试。")
    return server_url, token


def _build_opener():
    # Bypass corporate/VPN proxies for loopback 127.0.0.1
    return urlrequest.build_opener(urlrequest.ProxyHandler({}))


def _http_call(opener, method, url, token, body=None, timeout=2.0):
    headers = {"X-Bastion-Bridge-Token": token}
    data_bytes = None
    if body is not None:
        if isinstance(body, bytes):
            data_bytes = body
        else:
            data_bytes = body.encode("utf-8")
        headers["Content-Type"] = "text/plain; charset=utf-8"
    req = urlrequest.Request(url, data=data_bytes, headers=headers)
    req.get_method = lambda: method
    try:
        resp = opener.open(req, timeout=timeout)
        status = getattr(resp, "status", resp.getcode())
        raw = resp.read()
        resp.close()
        return status, raw.decode("utf-8", "replace")
    except HTTPError as err:
        raw = err.read() if hasattr(err, "read") else b""
        return err.code, raw.decode("utf-8", "replace")


def _capture_screen(exclude_current_row=False):
    try:
        rows = crt.Screen.CurrentRow or crt.Screen.Rows
        cols = crt.Screen.Columns or 120
        if exclude_current_row and rows > 1:
            rows -= 1
        lines = []
        for r in range(1, rows + 1):
            lines.append(crt.Screen.Get(r, 1, r, cols).rstrip())
        while lines and not lines[-1]:
            lines.pop()
        while lines and not lines[0]:
            lines.pop(0)
        return "\r\n".join(lines) + ("\r\n" if lines else "")
    except Exception:
        return ""


def _capture_live_line():
    try:
        row = crt.Screen.CurrentRow
        cols = crt.Screen.Columns or 120
        if not row or row <= 0:
            return ""
        raw = crt.Screen.Get(row, 1, row, cols)
        trimmed = raw.rstrip()
        if not trimmed:
            return ""
        col = getattr(crt.Screen, "CurrentColumn", 0) or 0
        if col > 1:
            disp_len = sum(2 if ord(ch) > 255 else 1 for ch in trimmed)
            extra = min(max((col - 1) - disp_len, 0), 8)
            trimmed += " " * extra
        return trimmed[:512]
    except Exception:
        return ""


def Main():
    # Wait up to 10s for connection (supports both attached tab and logon script mode)
    for _ in range(40):
        if crt.Session.Connected:
            break
        crt.Sleep(250)
    if not crt.Session.Connected:
        crt.Dialog.MessageBox("当前 SecureCRT 标签页尚未连接到服务器，请先通过堡垒机登录后再运行此脚本。")
        return

    crt.Screen.Synchronous = False

    try:
        server_url, token = _load_bridge_config()
    except Exception as exc:
        crt.Dialog.MessageBox(str(exc))
        return

    tab = crt.GetScriptTab()
    orig_caption = (tab.Caption or "SecureCRT").strip()
    if orig_caption.startswith(ASTR_PREFIX):
        orig_caption = orig_caption[len(ASTR_PREFIX):].strip()

    opener = _build_opener()
    init_screen = _capture_screen(exclude_current_row=True)
    init_live_line = _capture_live_line()
    quote_fn = getattr(urlparse, "quote", None) or urlparse.quote
    reg_url = (
        server_url
        + "/api/v1/bastion-ssh/client/register?format=text&client=securecrt&title="
        + quote_fn(orig_caption)
    )
    if init_live_line:
        reg_url += "&line=" + quote_fn(init_live_line)
    try:
        status, text = _http_call(opener, "POST", reg_url, token, init_screen, timeout=3.0)
    except Exception as exc:
        crt.Dialog.MessageBox("无法连接到本机星序服务 (" + server_url + "): " + str(exc))
        return
    if status < 200 or status >= 300:
        crt.Dialog.MessageBox("星序拒绝桥接注册 (HTTP %d): %s" % (status, text))
        return

    kv = {}
    for line in text.splitlines():
        if "=" in line:
            k, v = line.split("=", 1)
            kv[k.strip()] = v.strip()
    session_id = kv.get("SESSION_ID", "")
    log_path = kv.get("LOG_PATH", "")
    if not session_id:
        crt.Dialog.MessageBox("星序返回了无效的会话标识: " + text)
        return

    was_logging = bool(crt.Session.Logging)
    prev_log_path = str(crt.Session.LogFileName or "")
    started_our_log = False
    if log_path:
        try:
            if was_logging:
                crt.Session.Log(False)
            crt.Session.LogFileName = log_path
            crt.Session.Log(True, False, True)
            started_our_log = True
        except Exception:
            started_our_log = False

    try:
        tab.Caption = ASTR_PREFIX + orig_caption
    except Exception:
        pass

    poll_url = server_url + "/api/v1/bastion-ssh/client/" + quote_fn(session_id) + "/poll?format=text"
    close_url = server_url + "/api/v1/bastion-ssh/client/" + quote_fn(session_id) + "/close"
    consecutive_errors = 0

    try:
        while crt.Session.Connected:
            req_poll_url = poll_url
            if started_our_log:
                req_poll_url += "&line=" + quote_fn(_capture_live_line())
            try:
                status, data = _http_call(opener, "GET", req_poll_url, token, None, timeout=1.2)
                consecutive_errors = 0
            except Exception:
                consecutive_errors += 1
                if consecutive_errors >= 60:
                    break
                crt.Sleep(250)
                continue

            if status in (404, 410):
                break
            if status == 200 and data:
                normalized = data.replace("\r\n", "\r").replace("\n", "\r")
                crt.Screen.Send(normalized)

            crt.Sleep(120)
    finally:
        try:
            tab.Caption = orig_caption
        except Exception:
            pass
        try:
            if started_our_log:
                crt.Session.Log(False)
            if was_logging and prev_log_path:
                crt.Session.LogFileName = prev_log_path
                crt.Session.Log(True, True)
        except Exception:
            pass
        try:
            _http_call(opener, "POST", close_url, token, "", timeout=0.8)
        except Exception:
            pass


Main()
