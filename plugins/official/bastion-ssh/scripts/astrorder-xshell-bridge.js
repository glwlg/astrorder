// Astrorder Official Xshell Bridge Script (JScript / WSH ES3, zero external dependencies)
// Works with 100% genuine official NetSarang Xshell 6/7/8 after normal company bastion SSO login.
// Usage in Xshell:
//   1. Quick Command Bar (recommended): Add button -> Action: Run Script -> select this .js file.
//   2. Menu: Tools -> Script -> Run -> select this .js file.
//   3. Auto-attach: Default Session Properties -> Connection -> Logon Actions -> Logon Script.
// Note: This file is intentionally pure 7-bit ASCII (with \uXXXX escapes for Chinese UI labels)
// so Windows Script Host loads it cleanly under any Windows codepage (GBK/CP936, CP1252, UTF-8).

var ASTR_PREFIX = "\u3010\u661f\u5e8f\u3011"; // [Astrorder] tab prefix

function astrTrim(s) {
    if (!s) return "";
    return String(s).replace(/^\s+|\s+$/g, "");
}

function astrTrimRight(s) {
    if (!s) return "";
    return String(s).replace(/\s+$/, "");
}

function astrStripPrefix(title) {
    var t = astrTrim(title);
    if (t.indexOf(ASTR_PREFIX) === 0) {
        return astrTrim(t.substring(ASTR_PREFIX.length));
    }
    if (t.indexOf("[\u661f\u5e8f]") === 0) {
        return astrTrim(t.substring(4));
    }
    return t;
}

function astrReadTokenConfig(fso, shell) {
    var candidates = [];
    try {
        var envData = shell.ExpandEnvironmentStrings("%ASTRORDER_DATA_DIR%");
        if (envData && envData.indexOf("%") === -1) {
            candidates.push(envData + "\\bastion-ssh\\bridge-token.json");
        }
    } catch (e1) {}
    try {
        var localApp = shell.ExpandEnvironmentStrings("%LOCALAPPDATA%");
        if (localApp && localApp.indexOf("%") === -1) {
            candidates.push(localApp + "\\Astrorder\\data\\bastion-ssh\\bridge-token.json");
        }
    } catch (e2) {}

    var tokenPath = "";
    for (var i = 0; i < candidates.length; i++) {
        if (fso.FileExists(candidates[i])) {
            tokenPath = candidates[i];
            break;
        }
    }
    if (!tokenPath) {
        return {
            error: "\u672a\u627e\u5230\u661f\u5e8f\u6865\u63a5\u4ee4\u724c\u6587\u4ef6 (bridge-token.json)\uff0c\u8bf7\u786e\u8ba4\u661f\u5e8f\u5df2\u542f\u52a8\u4e14\u300c\u5821\u5792\u673a SSH \u7ec8\u7aef\u300d\u63d2\u4ef6\u5df2\u542f\u7528\u3002"
        };
    }

    var text = "";
    var ts = fso.OpenTextFile(tokenPath, 1, false);
    try {
        text = ts.ReadAll();
    } finally {
        ts.Close();
    }

    var mUrl = /"server_url"\s*:\s*"([^"]+)"/.exec(text);
    var mTok = /"token"\s*:\s*"([^"]+)"/.exec(text);
    if (!mUrl || !mTok) {
        return {
            error: "\u89e3\u6790 bridge-token.json \u5931\u8d25\uff0c\u8bf7\u91cd\u542f\u661f\u5e8f\u670d\u52a1\u540e\u91cd\u8bd5\u3002"
        };
    }

    return {
        serverUrl: mUrl[1].replace(/\\+/g, "\\").replace(/\/+$/, ""),
        token: mTok[1]
    };
}

function astrReadUtf8Response(req) {
    if (req.Status === 204) {
        return "";
    }
    try {
        var stream = new ActiveXObject("ADODB.Stream");
        stream.Type = 1; // adTypeBinary
        stream.Open();
        stream.Write(req.ResponseBody);
        stream.Position = 0;
        stream.Type = 2; // adTypeText
        stream.Charset = "utf-8";
        var out = stream.ReadText();
        stream.Close();
        return out;
    } catch (e) {
        try {
            return req.ResponseText || "";
        } catch (e2) {
            return "";
        }
    }
}

function astrHttpRequest(method, url, token, body, timeoutMs) {
    var req = new ActiveXObject("WinHttp.WinHttpRequest.5.1");
    // HTTPREQUEST_PROXYSETTING_DIRECT = 1: strictly bypass corporate/VPN proxies for 127.0.0.1
    try {
        req.SetProxy(1);
    } catch (eProxy) {}
    var t = timeoutMs || 1500;
    req.SetTimeouts(t, t, t, t);
    req.Open(method, url, false);
    req.SetRequestHeader("X-Bastion-Bridge-Token", token);
    if (body !== null && body !== undefined) {
        req.SetRequestHeader("Content-Type", "text/plain; charset=utf-8");
        req.Send(body);
    } else {
        req.Send();
    }
    return {
        status: req.Status,
        text: astrReadUtf8Response(req)
    };
}

function astrParseKV(text) {
    var out = {};
    var lines = String(text || "").split(/\r?\n/);
    for (var i = 0; i < lines.length; i++) {
        var line = lines[i];
        var eq = line.indexOf("=");
        if (eq > 0) {
            var k = astrTrim(line.substring(0, eq));
            var v = astrTrim(line.substring(eq + 1));
            out[k] = v;
        }
    }
    return out;
}

function astrCaptureScreenLines(excludeCurrentRow) {
    var lines = [];
    try {
        var totalRows = xsh.Screen.Rows;
        var cols = xsh.Screen.Columns;
        var curRow = xsh.Screen.CurrentRow;
        if (!totalRows || totalRows <= 0) totalRows = 24;
        if (!cols || cols <= 0) cols = 120;
        var maxRow = curRow > 0 && curRow <= totalRows ? curRow : totalRows;
        if (excludeCurrentRow && maxRow > 1) {
            maxRow = maxRow - 1;
        }
        for (var r = 1; r <= maxRow; r++) {
            var rawLine = xsh.Screen.Get(r, 1, r, cols);
            lines.push(astrTrimRight(rawLine));
        }
        while (lines.length > 0 && lines[lines.length - 1] === "") {
            lines.pop();
        }
        while (lines.length > 0 && lines[0] === "") {
            lines.shift();
        }
    } catch (e) {}
    return lines;
}

function astrCaptureLiveLine() {
    try {
        var row = xsh.Screen.CurrentRow;
        var cols = xsh.Screen.Columns;
        if (!row || row <= 0) return "";
        if (!cols || cols <= 0) cols = 120;
        var raw = xsh.Screen.Get(row, 1, row, cols);
        var trimmed = astrTrimRight(raw);
        if (!trimmed) return "";
        var col = 0;
        try {
            col = xsh.Screen.CurrentColumn;
        } catch (eCol) {}
        if (col > 1) {
            var dispLen = 0;
            for (var i = 0; i < trimmed.length; i++) {
                dispLen += trimmed.charCodeAt(i) > 255 ? 2 : 1;
            }
            var extraSpaces = (col - 1) - dispLen;
            if (extraSpaces > 0) {
                if (extraSpaces > 8) extraSpaces = 8;
                for (var s = 0; s < extraSpaces; s++) {
                    trimmed += " ";
                }
            }
        }
        if (trimmed.length > 512) {
            trimmed = trimmed.substring(0, 512);
        }
        return trimmed;
    } catch (e) {
        return "";
    }
}

function astrDiffScreenLines(prevLines, nextLines) {
    if (!nextLines || nextLines.length === 0) return "";
    if (!prevLines || prevLines.length === 0) {
        return nextLines.join("\r\n") + "\r\n";
    }
    // Check identical frame first (fast path)
    if (prevLines.length === nextLines.length) {
        var same = true;
        for (var i = 0; i < prevLines.length; i++) {
            if (prevLines[i] !== nextLines[i]) {
                same = false;
                break;
            }
        }
        if (same) return "";
    }
    // Find longest overlap where suffix of prevLines matches prefix of nextLines (scrolling output)
    var maxOverlap = prevLines.length < nextLines.length ? prevLines.length : nextLines.length;
    var bestOverlap = 0;
    for (var k = maxOverlap; k >= 1; k--) {
        var match = true;
        for (var j = 0; j < k; j++) {
            if (prevLines[prevLines.length - k + j] !== nextLines[j]) {
                match = false;
                break;
            }
        }
        if (match) {
            bestOverlap = k;
            break;
        }
    }
    // Also check common prefix when cursor advanced without full-screen scroll
    var commonPrefix = 0;
    while (
        commonPrefix < prevLines.length &&
        commonPrefix < nextLines.length &&
        prevLines[commonPrefix] === nextLines[commonPrefix]
    ) {
        commonPrefix++;
    }
    var startIdx = bestOverlap > commonPrefix ? bestOverlap : commonPrefix;
    if (startIdx >= nextLines.length) {
        return "";
    }
    return nextLines.slice(startIdx).join("\r\n") + "\r\n";
}

function astrGetFileSize(fso, filePath) {
    if (!filePath) return 0;
    try {
        if (fso.FileExists(filePath)) {
            return fso.GetFile(filePath).Size;
        }
    } catch (e) {}
    return 0;
}

function astrNormalizeForSend(data) {
    if (!data) return "";
    // Convert CRLF and LF to CR (\r) so Xshell submits commands cleanly as Enter key.
    return String(data).replace(/\r\n/g, "\r").replace(/\n/g, "\r");
}

function Main() {
    var fso = new ActiveXObject("Scripting.FileSystemObject");
    var shell = new ActiveXObject("WScript.Shell");

    // 1. Wait up to 10s for connection (supports both already-logged-in tabs and Logon Script mode).
    for (var w = 0; w < 40; w++) {
        try {
            if (xsh.Session.Connected) break;
        } catch (eConn) {}
        xsh.Session.Sleep(250);
    }

    var isConnected = false;
    try {
        isConnected = Boolean(xsh.Session.Connected);
    } catch (eConn2) {
        isConnected = false;
    }
    if (!isConnected) {
        xsh.Dialog.MsgBox("\u5f53\u524d Xshell \u6807\u7b7e\u9875\u5c1a\u672a\u8fde\u63a5\u5230\u670d\u52a1\u5668\uff0c\u8bf7\u5148\u901a\u8fc7\u5821\u5792\u673a\u767b\u5f55\u540e\u518d\u8fd0\u884c\u6b64\u811a\u672c\u3002");
        return;
    }

    // Keep terminal rendering asynchronous so user interaction in Xshell stays 100% smooth.
    try {
        xsh.Screen.Synchronous = false;
    } catch (eSync) {}

    // 2. Load local loopback bridge token.
    var cfg = astrReadTokenConfig(fso, shell);
    if (cfg.error) {
        xsh.Dialog.MsgBox(cfg.error);
        return;
    }

    var origTitle = "";
    try {
        origTitle = astrStripPrefix(xsh.Session.TabText);
    } catch (eTitle) {
        origTitle = "Xshell";
    }
    if (!origTitle) origTitle = "Xshell";

    var initLines = astrCaptureScreenLines(true);
    var initLiveLine = astrCaptureLiveLine();
    var initBody = initLines.length > 0 ? initLines.join("\r\n") + "\r\n" : "";

    // 3. Register this live Xshell tab with Astrorder over loopback.
    var regUrl = cfg.serverUrl + "/api/v1/bastion-ssh/client/register?format=text&client=xshell&title=" + encodeURIComponent(origTitle);
    if (initLiveLine) {
        regUrl += "&line=" + encodeURIComponent(initLiveLine);
    }
    var regResp;
    try {
        regResp = astrHttpRequest("POST", regUrl, cfg.token, initBody, 3000);
    } catch (eReg) {
        xsh.Dialog.MsgBox(
            "\u65e0\u6cd5\u8fde\u63a5\u5230\u672c\u673a\u661f\u5e8f\u670d\u52a1 (" + cfg.serverUrl + ")\uff1a" + (eReg.message || eReg.description || String(eReg))
        );
        return;
    }
    if (regResp.status < 200 || regResp.status >= 300) {
        xsh.Dialog.MsgBox(
            "\u661f\u5e8f\u62d2\u7edd\u6865\u63a5\u6ce8\u518c (HTTP " + regResp.status + ")\uff1a" + regResp.text
        );
        return;
    }

    var kv = astrParseKV(regResp.text);
    var sessionId = kv["SESSION_ID"] || "";
    var logPath = kv["LOG_PATH"] || "";
    if (!sessionId) {
        xsh.Dialog.MsgBox("\u661f\u5e8f\u8fd4\u56de\u4e86\u65e0\u6548\u7684\u4f1a\u8bdd\u6807\u8bc6\uff1a" + regResp.text);
        return;
    }

    // 4. Enable native Xshell session logging to the server-owned log path (with automatic screen-diff fallback).
    var wasLogging = false;
    var prevLogPath = "";
    var startedOurLog = false;
    var logActive = false;
    try {
        wasLogging = Boolean(xsh.Session.Logging);
    } catch (eLogCheck) {}
    try {
        prevLogPath = String(xsh.Session.LogFilePath || "");
    } catch (ePrevPath) {}

    if (logPath) {
        try {
            if (wasLogging) {
                xsh.Session.StopLog();
            }
            xsh.Session.LogFilePath = logPath;
            xsh.Session.StartLog();
            startedOurLog = true;
            logActive = true;
            try {
                if (xsh.Session.Logging === false) {
                    logActive = false;
                }
            } catch (eLoggingState) {}
        } catch (eStartLog) {
            logActive = false;
        }
    }

    // Mark the Xshell tab title so the user can tell at a glance that Astrorder is attached.
    try {
        xsh.Session.TabText = ASTR_PREFIX + origTitle;
    } catch (eMarkTab) {}

    var prevScreenLines = initLines;
    var logConfirmed = false;
    var pendingLogVerifySince = 0;
    var screenBeforeSend = initLines;
    var consecutiveErrors = 0;
    var pollBaseUrl = cfg.serverUrl + "/api/v1/bastion-ssh/client/" + encodeURIComponent(sessionId) + "/poll?format=text";
    var outputUrl = cfg.serverUrl + "/api/v1/bastion-ssh/client/" + encodeURIComponent(sessionId) + "/output?format=text";
    var closeUrl = cfg.serverUrl + "/api/v1/bastion-ssh/client/" + encodeURIComponent(sessionId) + "/close";

    try {
        while (true) {
            var stillConnected = false;
            try {
                stillConnected = Boolean(xsh.Session.Connected);
            } catch (eCheck) {
                stillConnected = false;
            }
            if (!stillConnected) {
                break;
            }

            // Detect dynamic tab-title changes (e.g. jump host switches) and keep Astrorder synced.
            var pollUrl = pollBaseUrl;
            try {
                var curTab = String(xsh.Session.TabText || "");
                if (curTab && curTab.indexOf(ASTR_PREFIX) !== 0) {
                    var cleanNew = astrStripPrefix(curTab);
                    if (cleanNew && cleanNew !== origTitle) {
                        origTitle = cleanNew;
                        pollUrl = pollBaseUrl + "&title=" + encodeURIComponent(origTitle);
                    }
                    xsh.Session.TabText = ASTR_PREFIX + origTitle;
                }
            } catch (eTabSync) {}

            // Sync current uncommitted cursor line (e.g. shell prompt / live typing) when native log mode is active.
            if (logActive) {
                var liveLine = astrCaptureLiveLine();
                pollUrl += "&line=" + encodeURIComponent(liveLine);
            }

            // Non-blocking instant poll (<1ms on loopback) so Xshell UI stays 100% responsive.
            var pollResp = null;
            try {
                pollResp = astrHttpRequest("GET", pollUrl, cfg.token, null, 1200);
                consecutiveErrors = 0;
            } catch (ePoll) {
                consecutiveErrors++;
                if (consecutiveErrors >= 60) {
                    break;
                }
                xsh.Session.Sleep(250);
                continue;
            }

            if (pollResp.status === 404 || pollResp.status === 410) {
                // Disconnected cleanly from Astrorder UI.
                break;
            }

            if (pollResp.status === 200 && pollResp.text && pollResp.text.length > 0) {
                if (logActive && !logConfirmed && pendingLogVerifySince === 0) {
                    screenBeforeSend = astrCaptureScreenLines();
                    pendingLogVerifySince = (new Date()).getTime();
                }
                var toSend = astrNormalizeForSend(pollResp.text);
                xsh.Screen.Send(toSend);
            }

            // Verify native log file is receiving data; if blocked/buffered after a command, seamlessly
            // switch to screen-diff streaming via POST /output so commands never hang waiting for log flush.
            if (logActive && !logConfirmed) {
                if (astrGetFileSize(fso, logPath) > 0) {
                    logConfirmed = true;
                } else if (pendingLogVerifySince > 0 && ((new Date()).getTime() - pendingLogVerifySince) > 1800) {
                    var checkLines = astrCaptureScreenLines();
                    var checkDiff = astrDiffScreenLines(screenBeforeSend, checkLines);
                    if (checkDiff.length > 0) {
                        logActive = false;
                        prevScreenLines = checkLines;
                        try {
                            astrHttpRequest("POST", outputUrl, cfg.token, checkDiff, 1500);
                        } catch (ePushInit) {}
                    }
                }
            } else if (!logActive) {
                var curLines = astrCaptureScreenLines();
                var diffText = astrDiffScreenLines(prevScreenLines, curLines);
                if (diffText.length > 0) {
                    prevScreenLines = curLines;
                    try {
                        astrHttpRequest("POST", outputUrl, cfg.token, diffText, 1500);
                    } catch (ePush) {}
                }
            }

            // Native Xshell Sleep pumps the Xshell message loop so typing & UI stay silky smooth.
            xsh.Session.Sleep(120);
        }
    } finally {
        try {
            xsh.Session.TabText = origTitle;
        } catch (eRestoreTab) {}
        try {
            if (startedOurLog) {
                xsh.Session.StopLog();
            }
            if (wasLogging && prevLogPath) {
                xsh.Session.LogFilePath = prevLogPath;
                xsh.Session.StartLog();
            }
        } catch (eRestoreLog) {}
        try {
            astrHttpRequest("POST", closeUrl, cfg.token, "", 800);
        } catch (eClose) {}
    }
}
