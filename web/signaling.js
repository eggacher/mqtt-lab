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
  var DEFAULT_WS_PORT = 8084;

  // 网页端默认 WS 地址 = ws://<页面所在主机>:8084。
  // 从 Mac 的 :8090 打开（例如 http://192.168.2.16:8090/）时自动变成 192.168.2.16。
  function defaultWsUrl() {
    var host = (typeof location !== "undefined" && location.hostname) ? location.hostname : "localhost";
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
  function mqttOptions(clientId) {
    return {
      clientId: clientId,
      protocolVersion: 4,
      clean: true,
      keepalive: 30,
      connectTimeout: 5000,
      reconnectPeriod: 0,
      resubscribe: false
    };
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
    publishSignal: publishSignal,
    setStatus: setStatus,
    setBanner: setBanner,
    urlParam: urlParam
  };
})();
