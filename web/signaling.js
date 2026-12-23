// signaling.js —— 观看端（app.js）与假摄像头（fakecam.js）共用的小工具。
//
// 信令协议（与 android/ 端逐字一致的共用合同）：
//   主题：webrtc/{camId}/cmd   观看端 → 摄像头端（摄像头端订阅，QoS 1）
//         webrtc/{camId}/event 摄像头端 → 观看端（观看端订阅，QoS 1）
//   所有消息 retain=false，UTF-8 JSON，带 v=1 / type / from / to。
//   本文件只放公共工具（viewerId、消息摘要、日志、QoS 1 发布），不承载业务状态机。
(function () {
  "use strict";

  // camId 合同：`[a-z0-9-]{1,32}`，默认 phone。
  var CAM_ID_RE = /^[a-z0-9-]{1,32}$/;
  var DEFAULT_WS_PORT = 8086;

  // HTTPS 使用同域反代；HTTP 使用页面所在主机的 8086 端口。
  // 从 Mac 的 :8090 打开（例如 http://192.168.2.16:8090/）时自动变成 192.168.2.16。
  function defaultWsUrl() {
    var host = (typeof location !== "undefined" && location.hostname) ? location.hostname : "localhost";
    if (typeof location !== "undefined" && location.protocol === "https:") return "wss://" + location.host + "/mqtt";
    if (host === "[::1]") host = "localhost";
    return "ws://" + host + ":" + DEFAULT_WS_PORT;
  }

  function isValidCamId(camId) {
    return CAM_ID_RE.test(camId);
  }

  // 观看端 viewerId：8 位随机十六进制（4 字节 → 8 hex 字符）。
  function randomViewerId() {
    var bytes = new Uint8Array(4);
    if (window.crypto && window.crypto.getRandomValues) {
      window.crypto.getRandomValues(bytes);
    } else {
      for (var i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
    }
    var out = "";
    for (var j = 0; j < bytes.length; j++) out += bytes[j].toString(16).padStart(2, "0");
    return out;
  }

  function randomHex(len) {
    var bytes = new Uint8Array(Math.ceil(len / 2));
    if (window.crypto && window.crypto.getRandomValues) {
      window.crypto.getRandomValues(bytes);
    } else {
      for (var i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
    }
    var out = "";
    for (var j = 0; j < bytes.length; j++) out += bytes[j].toString(16).padStart(2, "0");
    return out.slice(0, len);
  }

  function decodePayload(payload) {
    if (typeof payload === "string") return payload;
    if (payload instanceof ArrayBuffer) return new TextDecoder().decode(new Uint8Array(payload));
    if (ArrayBuffer.isView(payload)) {
      return new TextDecoder().decode(new Uint8Array(payload.buffer, payload.byteOffset, payload.byteLength));
    }
    return String(payload);
  }

  function parseSignal(text) {
    try {
      var msg = JSON.parse(text);
      if (!msg || typeof msg !== "object" || Array.isArray(msg)) return null;
      return msg;
    } catch (err) {
      return null;
    }
  }

  // 日志里的信令摘要：SDP 截断（保留长度 + 开头片段），candidate 也截断，避免刷屏。
  function formatSignal(msg) {
    var clone = Object.assign({}, msg);
    if (typeof clone.sdp === "string") {
      var head = clone.sdp.slice(0, 64).replace(/\r?\n/g, "\\n");
      clone.sdp = "<SDP " + clone.sdp.length + " 字符: " + head + "…>";
    }
    if (typeof clone.candidate === "string" && clone.candidate.length > 72) {
      clone.candidate = clone.candidate.slice(0, 72) + "…";
    }
    if (typeof clone.detail === "string" && clone.detail.length > 96) {
      clone.detail = clone.detail.slice(0, 96) + "…";
    }
    return JSON.stringify(clone);
  }

  // 日志面板：每行 [时间] [TAG] 文本，最多保留 400 行，自动滚到底部。
  function createLogger(el) {
    var MAX_LINES = 400;
    function log(level, tag, text) {
      if (!el) return;
      var line = document.createElement("span");
      line.className = "log-line " + level;
      var ts = document.createElement("span");
      ts.className = "ts";
      ts.textContent = new Date().toLocaleTimeString("zh-CN", { hour12: false }) + "." +
        String(new Date().getMilliseconds()).padStart(3, "0");
      var tg = document.createElement("span");
      tg.className = "tag";
      tg.textContent = tag;
      var body = document.createElement("span");
      body.textContent = text;
      line.appendChild(ts);
      line.appendChild(tg);
      line.appendChild(body);
      el.appendChild(line);
      while (el.childElementCount > MAX_LINES) el.removeChild(el.firstElementChild);
      el.scrollTop = el.scrollHeight;
    }
    return {
      log: log,
      sys: function (text) { log("sys", "SYS", text); },
      tx: function (text) { log("tx", "TX", text); },
      rx: function (text) { log("rx", "RX", text); },
      warn: function (text) { log("warn", "WARN", text); },
      err: function (text) { log("err", "ERR", text); },
      clear: function () { if (el) el.textContent = ""; }
    };
  }

  // mqtt.js v5 连接参数：协议版本固定 4（MQTT 3.1.1）。
  // brokerapp 把 MinimumProtocolVersion 设为 4，只按 3.1.1 验证；关闭自动重连，
  // 让「开始观看 / 开始直播」按钮行为确定、状态栏清晰。
  function mqttOptions(clientId, auth) {
    var options = {
      clientId: clientId,
      protocolVersion: 4,
      clean: true,
      keepalive: 30,
      connectTimeout: 5000,
      reconnectPeriod: 0,
      resubscribe: false
    };
    if (auth && (auth.username || auth.password)) {
      if (auth.username) options.username = auth.username;
      if (auth.password) options.password = auth.password;
    }
    return options;
  }

  function mqttAuthError(err) {
    if (!err) return "";
    if (err.code === 4) return "MQTT 用户名或密码错误，请检查账号密码";
    if (err.code === 5) return "MQTT 未授权，请检查账号密码";
    return "";
  }

  // QoS 1 发布一条信令；retain 必须为 false（合同要求）。
  function publishSignal(client, topic, msg) {
    return new Promise(function (resolve, reject) {
      if (!client || !client.connected) {
        reject(new Error("MQTT 未连接"));
        return;
      }
      client.publish(topic, JSON.stringify(msg), { qos: 1, retain: false }, function (err) {
        if (err) reject(err);
        else resolve();
      });
    });
  }

  // 状态栏小工具：更新 <strong> 文本与前面的圆点颜色（ok/warn/bad/空）。
  function setStatus(itemEl, text, level) {
    if (!itemEl) return;
    var strong = itemEl.querySelector("strong");
    if (strong) strong.textContent = text;
    var dot = itemEl.querySelector(".dot");
    if (dot) dot.className = "dot" + (level ? " " + level : "");
  }

  function setBanner(el, text, isError) {
    if (!el) return;
    if (!text) {
      el.classList.remove("show", "error");
      el.textContent = "";
      return;
    }
    el.textContent = text;
    el.classList.add("show");
    el.classList.toggle("error", !!isError);
  }

  function urlParam(name) {
    return new URLSearchParams(window.location.search).get(name);
  }

  // ---------- ICE 服务器配置（观看端 / 假摄像头共用） ----------

  // 预设：无 / 国内公共 STUN（第三方公共服务，可能不可用；生产/远程实验建议自建 coturn，见 docs/turn.md）
  var ICE_PRESETS = {
    none: { stun: "", turn: "" },
    cn: {
      stun: "stun:stun.miwifi.com:3478\nstun:stun.qq.com:3478\nstun:stun.chat.bilibili.com:3478",
      turn: ""
    }
  };

  function splitLines(text) {
    return String(text || "").split(/\r?\n/).map(function (s) { return s.trim(); }).filter(Boolean);
  }

  // 把页面上的 STUN 多行 + TURN 多行 + 用户名/密码组装成 RTCConfiguration.iceServers 形状。
  function buildIceServers(prefs) {
    prefs = prefs || {};
    var servers = [];
    splitLines(prefs.stunText).forEach(function (url) {
      servers.push({ urls: url });
    });
    var turnUrls = splitLines(prefs.turnUrlsText);
    if (turnUrls.length) {
      var entry = { urls: turnUrls };
      var username = String(prefs.turnUsername || "").trim();
      var credential = String(prefs.turnCredential || "");
      if (username !== "") entry.username = username;
      if (credential !== "") entry.credential = credential;
      servers.push(entry);
    }
    return servers;
  }

  // 校验/清洗 offer.iceServers（协议补充的可选字段）。
  // 形状不合法时返回 null；合法数组（包括空数组 []）返回规范化后的副本。
  function sanitizeIceServers(raw) {
    if (!Array.isArray(raw)) return null;
    var out = [];
    raw.forEach(function (item) {
      if (!item || typeof item !== "object") return;
      var urls = item.urls;
      if (typeof urls === "string") urls = [urls];
      if (!Array.isArray(urls)) return;
      urls = urls.filter(function (u) { return typeof u === "string" && u.trim() !== ""; })
        .map(function (u) { return u.trim(); });
      if (!urls.length) return;
      var server = { urls: urls };
      if (typeof item.username === "string" && item.username !== "") server.username = item.username;
      if (typeof item.credential === "string" && item.credential !== "") server.credential = item.credential;
      out.push(server);
    });
    return out;
  }

  function describeIceServers(servers) {
    if (!servers || !servers.length) return "空（仅 host candidate）";
    return servers.map(function (s) {
      var urls = typeof s.urls === "string" ? s.urls : (s.urls || []).join(",");
      return urls + (s.username ? " [user=" + s.username + "]" : "");
    }).join("; ");
  }

  function saveIcePrefs(key, prefs) {
    try { window.localStorage.setItem(key, JSON.stringify(prefs)); } catch (err) { /* 隐私模式可能禁用 localStorage */ }
  }

  function loadIcePrefs(key) {
    try {
      var raw = window.localStorage.getItem(key);
      if (!raw) return null;
      var val = JSON.parse(raw);
      return (val && typeof val === "object") ? val : null;
    } catch (err) {
      return null;
    }
  }

  // ---------- ICE 诊断：候选解析 / 结论 / 时间线 / selected candidate-pair ----------

  function joinAddrPort(address, port) {
    if (address === undefined || address === null || address === "") return "—";
    var a = String(address);
    if (a.indexOf(":") >= 0 && a.charAt(0) !== "[") a = "[" + a + "]";
    if (port === undefined || port === null || port === "") return a;
    return a + ":" + port;
  }

  // 解析 SDP candidate 行：
  // candidate:<foundation> <component> <protocol> <priority> <address> <port> typ <type> [raddr <addr> rport <port> ...]
  function parseCandidate(candidateStr) {
    if (typeof candidateStr !== "string") return null;
    var raw = candidateStr.trim();
    if (!raw) return null;
    var m = /^candidate:(\S+)\s+(\d+)\s+(\S+)\s+(\d+)\s+(\S+)\s+(\d+)\s+typ\s+(\S+)(.*)$/.exec(raw);
    if (!m) {
      m = /^(\S+)\s+(\d+)\s+(\S+)\s+(\d+)\s+(\S+)\s+(\d+)\s+typ\s+(\S+)(.*)$/.exec(raw);
    }
    if (!m) return null;
    var parsed = {
      foundation: m[1],
      component: m[2],
      protocol: m[3].toLowerCase(),
      priority: m[4],
      address: m[5],
      port: m[6],
      type: m[7].toLowerCase(),
      raddr: null,
      rport: null,
      raw: raw
    };
    var rest = m[8] || "";
    var rm = /\braddr\s+(\S+)/.exec(rest);
    if (rm) parsed.raddr = rm[1];
    var rp = /\brport\s+(\d+)/.exec(rest);
    if (rp) parsed.rport = rp[1];
    return parsed;
  }

  // 候选文本：类型 地址:端口 协议（有 raddr/rport 时追加显示）
  function formatParsedCandidate(c) {
    if (!c) return "";
    var text = c.type + " " + joinAddrPort(c.address, c.port) + " " + c.protocol;
    if (c.raddr) {
      text += "（raddr " + joinAddrPort(c.raddr, c.rport) + "）";
    }
    return text;
  }

  function formatCandidate(candidateStr) {
    var c = parseCandidate(candidateStr);
    return c ? formatParsedCandidate(c) : String(candidateStr || "");
  }

  // getStats 里 local-candidate / remote-candidate 的格式
  function formatStatsCandidate(c) {
    if (!c) return "未知";
    var type = c.candidateType || c.type || "未知";
    var address = c.address || c.ip || "";
    var port = (c.port === undefined || c.port === null) ? "" : c.port;
    var protocol = c.protocol || "—";
    return type + " " + joinAddrPort(address, port) + " " + protocol;
  }

  // 三种结论（与 Android 端约定一致）：
  //   两边都是 host → 局域网直连；含 srflx/prflx 且无 relay → 打洞直连；任一方 relay → TURN 中继。
  function concludePair(localType, remoteType) {
    if (!localType || !remoteType) return "等待 ICE 连通后判断";
    var types = [localType, remoteType];
    if (types.indexOf("relay") >= 0) return "TURN 中继";
    if (localType === "host" && remoteType === "host") return "局域网直连";
    if (types.indexOf("srflx") >= 0 || types.indexOf("prflx") >= 0) return "打洞直连";
    return "等待 ICE 连通后判断";
  }

  // 从 pc.getStats() 的 RTCStatsReport 取选中的 candidate-pair（nominated/selected 为真），
  // 再按 localCandidateId / remoteCandidateId 关联 local-candidate / remote-candidate。
  function extractSelectedPair(report) {
    if (!report) return null;
    var pairs = [];
    var locals = {};
    var remotes = {};
    var transports = [];
    report.forEach(function (r) {
      if (!r || !r.type) return;
      if (r.type === "candidate-pair") pairs.push(r);
      else if (r.type === "local-candidate") locals[r.id] = r;
      else if (r.type === "remote-candidate") remotes[r.id] = r;
      else if (r.type === "transport") transports.push(r);
    });
    if (!pairs.length) return null;

    var selected = null;
    var i;
    for (i = 0; i < pairs.length; i++) {
      if (pairs[i].selected === true) { selected = pairs[i]; break; }
    }
    if (!selected) {
      for (i = 0; i < pairs.length; i++) {
        if (pairs[i].nominated === true && (pairs[i].state === "succeeded" || !pairs[i].state)) {
          selected = pairs[i];
          break;
        }
      }
    }
    if (!selected) {
      for (i = 0; i < transports.length; i++) {
        var sid = transports[i].selectedCandidatePairId;
        if (!sid) continue;
        for (var j = 0; j < pairs.length; j++) {
          if (pairs[j].id === sid) { selected = pairs[j]; break; }
        }
        if (selected) break;
      }
    }
    if (!selected) {
      for (i = 0; i < pairs.length; i++) {
        if (pairs[i].nominated === true) { selected = pairs[i]; break; }
      }
    }
    if (!selected) return null;

    var local = locals[selected.localCandidateId] || null;
    var remote = remotes[selected.remoteCandidateId] || null;
    return {
      localId: selected.localCandidateId || "",
      remoteId: selected.remoteCandidateId || "",
      localType: local ? (local.candidateType || "") : "",
      remoteType: remote ? (remote.candidateType || "") : "",
      localText: formatStatsCandidate(local),
      remoteText: formatStatsCandidate(remote),
      rttMs: (typeof selected.currentRoundTripTime === "number") ? selected.currentRoundTripTime * 1000 : null,
      bytesSent: selected.bytesSent || 0,
      bytesReceived: selected.bytesReceived || 0,
      state: selected.state || "",
      nominated: !!selected.nominated,
      selected: !!selected.selected
    };
  }

  function formatClockMs() {
    var d = new Date();
    return d.toLocaleTimeString("zh-CN", { hour12: false }) + "." + String(d.getMilliseconds()).padStart(3, "0");
  }

  // 诊断面板：本地候选、远端候选、选中候选对/RTT、结论、ICE 状态时间线。
  // 观看端与假摄像头传入相同的元素 id，保证两端字段与读法一致。
  function createIceDiag(opts) {
    opts = opts || {};
    var localEl = opts.localEl;
    var remoteEl = opts.remoteEl;
    var pairEl = opts.pairEl;
    var conclusionEl = opts.conclusionEl;
    var timelineEl = opts.timelineEl;
    var localCountEl = opts.localCountEl;
    var remoteCountEl = opts.remoteCountEl;
    var localSeen = {};
    var remoteSeen = {};
    var localCount = 0;
    var remoteCount = 0;
    var lastIceState = "";

    function appendCandidate(container, seen, parsed, raw, isLocal) {
      if (!container) return false;
      var key = parsed ? parsed.raw : String(raw);
      if (seen[key]) return false;
      seen[key] = true;
      var row = document.createElement("div");
      row.className = "diag-item";
      var badge = document.createElement("span");
      var type = parsed ? parsed.type : "unknown";
      badge.className = "cand-badge cand-" + type;
      badge.textContent = type;
      row.appendChild(badge);
      var body = document.createElement("span");
      body.className = "cand-text";
      if (parsed) {
        var text = joinAddrPort(parsed.address, parsed.port) + " " + parsed.protocol;
        if (parsed.raddr) text += " · raddr " + joinAddrPort(parsed.raddr, parsed.rport);
        body.textContent = text;
      } else {
        body.textContent = String(raw).slice(0, 160);
      }
      row.appendChild(body);
      row.title = parsed ? parsed.raw : String(raw);
      container.appendChild(row);
      return true;
    }

    return {
      reset: function () {
        localSeen = {};
        remoteSeen = {};
        localCount = 0;
        remoteCount = 0;
        lastIceState = "";
        if (localEl) localEl.textContent = "";
        if (remoteEl) remoteEl.textContent = "";
        if (localCountEl) localCountEl.textContent = "0";
        if (remoteCountEl) remoteCountEl.textContent = "0";
        if (timelineEl) timelineEl.textContent = "";
        if (pairEl) pairEl.textContent = "等待 ICE 连通（candidate-pair 尚未选中）";
        if (conclusionEl) {
          conclusionEl.textContent = "等待 ICE 连通后判断";
          conclusionEl.className = "diag-conclusion";
        }
        this._lastInfo = null;
      },
      addLocal: function (candidateStr) {
        var parsed = parseCandidate(candidateStr);
        if (appendCandidate(localEl, localSeen, parsed, candidateStr, true)) {
          localCount++;
          if (localCountEl) localCountEl.textContent = String(localCount);
        }
      },
      addRemote: function (candidateStr) {
        var parsed = parseCandidate(candidateStr);
        if (appendCandidate(remoteEl, remoteSeen, parsed, candidateStr, false)) {
          remoteCount++;
          if (remoteCountEl) remoteCountEl.textContent = String(remoteCount);
        }
      },
      recordIceState: function (state) {
        if (!state || state === lastIceState) return;
        lastIceState = state;
        if (!timelineEl) return;
        var row = document.createElement("div");
        row.className = "diag-item timeline-item";
        row.dataset.state = state;
        var ts = document.createElement("span");
        ts.className = "ts";
        ts.textContent = formatClockMs();
        var value = document.createElement("span");
        value.className = "state state-" + state;
        value.textContent = state;
        row.appendChild(ts);
        row.appendChild(value);
        timelineEl.appendChild(row);
        timelineEl.scrollTop = timelineEl.scrollHeight;
      },
      updateSelectedPair: function (info) {
        if (!info) {
          if (pairEl) pairEl.textContent = "等待 ICE 连通（candidate-pair 尚未选中）";
          if (conclusionEl) {
            conclusionEl.textContent = "等待 ICE 连通后判断";
            conclusionEl.className = "diag-conclusion";
          }
          return;
        }
        this._lastInfo = info;
        if (pairEl) {
          pairEl.textContent = "";
          var line1 = document.createElement("div");
          line1.textContent = "本地：" + info.localText + (info.localId ? "（localCandidateId=" + info.localId + "）" : "");
          var line2 = document.createElement("div");
          line2.textContent = "远端：" + info.remoteText + (info.remoteId ? "（remoteCandidateId=" + info.remoteId + "）" : "");
          var line3 = document.createElement("div");
          var rtt = (info.rttMs === null || info.rttMs === undefined) ? "—" : info.rttMs.toFixed(1) + " ms";
          line3.textContent = "RTT：" + rtt + " · bytesSent=" + info.bytesSent + " · bytesReceived=" + info.bytesReceived;
          pairEl.appendChild(line1);
          pairEl.appendChild(line2);
          pairEl.appendChild(line3);
        }
        var conclusion = concludePair(info.localType, info.remoteType);
        if (conclusionEl) {
          conclusionEl.textContent = conclusion;
          var cls = "";
          if (conclusion === "局域网直连") cls = "lan";
          else if (conclusion === "打洞直连") cls = "p2p";
          else if (conclusion === "TURN 中继") cls = "relay";
          conclusionEl.className = "diag-conclusion" + (cls ? " " + cls : "");
        }
      }
    };
  }

  window.LabSignal = {
    CAM_ID_RE: CAM_ID_RE,
    DEFAULT_WS_PORT: DEFAULT_WS_PORT,
    defaultWsUrl: defaultWsUrl,
    isValidCamId: isValidCamId,
    randomViewerId: randomViewerId,
    randomHex: randomHex,
    decodePayload: decodePayload,
    parseSignal: parseSignal,
    formatSignal: formatSignal,
    createLogger: createLogger,
    mqttOptions: mqttOptions,
    mqttAuthError: mqttAuthError,
    publishSignal: publishSignal,
    setStatus: setStatus,
    setBanner: setBanner,
    urlParam: urlParam,
    ICE_PRESETS: ICE_PRESETS,
    buildIceServers: buildIceServers,
    sanitizeIceServers: sanitizeIceServers,
    describeIceServers: describeIceServers,
    saveIcePrefs: saveIcePrefs,
    loadIcePrefs: loadIcePrefs,
    parseCandidate: parseCandidate,
    formatCandidate: formatCandidate,
    formatParsedCandidate: formatParsedCandidate,
    formatStatsCandidate: formatStatsCandidate,
    concludePair: concludePair,
    extractSelectedPair: extractSelectedPair,
    createIceDiag: createIceDiag,
    joinAddrPort: joinAddrPort
  };
})();
