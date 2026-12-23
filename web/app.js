// app.js —— 网页观看端：MQTT（mqtt.js，WebSocket）传信令 + WebRTC 收视频。
//
// 严格对应信令协议（观看端步骤 1~5）：
//   1. 连上 broker（ws://），订阅 webrtc/{camId}/event（QoS 1）。
//   2. RTCPeerConnection 加两个 transceiver：video recvonly、audio recvonly。
//   3. createOffer → setLocalDescription → 发 offer（webrtc/{camId}/cmd）→ 产生本地候选就发 candidate。
//   4. 收到 answer（to 是自己）→ setRemoteDescription；收到 candidate（to 是自己）→ addIceCandidate。
//   5. ontrack 拿到流就播放；挂断：发 bye，关闭 PC，退订。
// 所有信令消息 retain=false；观看端只处理 to 等于自己 viewerId 的消息（bye/state 也遵守）。
(function () {
  "use strict";

  var L = window.LabSignal;
  var $ = function (id) { return document.getElementById(id); };

  var wsInput = $("wsUrl");
  var mqttUsername = $("mqttUsername");
  var mqttPassword = $("mqttPassword");
  var camInput = $("camId");
  var stunUrlsInput = $("stunUrls");
  var turnUrlsInput = $("turnUrls");
  var turnUsernameInput = $("turnUsername");
  var turnCredentialInput = $("turnCredential");
  var sendIceServersInput = $("sendIceServers");
  var presetNoneBtn = $("presetNoneBtn");
  var presetCnStunBtn = $("presetCnStunBtn");
  var startBtn = $("startBtn");
  var hangupBtn = $("hangupBtn");
  var bannerEl = $("banner");
  var mqttStatusEl = $("mqttStatus");
  var pcStatusEl = $("pcStatus");
  var camStateEl = $("camState");
  var viewerIdEl = $("viewerId");
  var videoEl = $("remoteVideo");
  var placeholderEl = $("videoPlaceholder");
  var videoSourceEl = $("videoSource");
  var clearLogBtn = $("clearLogBtn");

  var logger = L.createLogger($("log"));
  var diag = L.createIceDiag({
    localEl: $("iceLocalCandidates"),
    remoteEl: $("iceRemoteCandidates"),
    pairEl: $("iceSelectedPair"),
    conclusionEl: $("iceConclusion"),
    timelineEl: $("iceTimeline"),
    localCountEl: $("iceLocalCount"),
    remoteCountEl: $("iceRemoteCount")
  });
  var ICE_STORAGE_KEY = "mqttlab.ice.viewer.v1";

  var state = {
    active: false,
    session: 0,
    wsUrl: "",
    camId: "",
    viewerId: "",
    iceServers: [],
    sendIceServers: true,
    client: null,
    pc: null,
    topicEvent: "",
    offerPublished: false,
    pendingLocalCandidates: [],
    pendingRemoteCandidates: [],
    statsTimer: null,
    prevStats: null,
    playTimer: null
  };

  // ---------- 界面初始化 ----------

  wsInput.value = L.urlParam("ws") || L.defaultWsUrl();
  camInput.value = L.urlParam("cam") || "phone";
  var authKey = "mqttlab.auth.v1";
  var savedAuth = L.loadIcePrefs(authKey) || {};
  var urlUser = L.urlParam("u");
  var urlPassword = L.urlParam("P");
  mqttUsername.value = urlUser !== null ? urlUser : (savedAuth.username || "");
  mqttPassword.value = urlPassword !== null ? urlPassword : (savedAuth.password || "");
  function saveAuth() {
    L.saveIcePrefs(authKey, { username: mqttUsername.value, password: mqttPassword.value });
  }
  [mqttUsername, mqttPassword].forEach(function (el) { el.addEventListener("input", saveAuth); });
  saveAuth();


  // ICE 服务器配置：localStorage 持久化；旧的 ?stun=... 参数仍兼容（覆盖 STUN 多行框）。
  var savedIce = L.loadIcePrefs(ICE_STORAGE_KEY);
  if (savedIce) {
    stunUrlsInput.value = savedIce.stunText || "";
    turnUrlsInput.value = savedIce.turnUrlsText || "";
    turnUsernameInput.value = savedIce.turnUsername || "";
    turnCredentialInput.value = savedIce.turnCredential || "";
    sendIceServersInput.checked = savedIce.sendIceServers !== false;
  }
  var legacyStun = L.urlParam("stun");
  if (legacyStun) {
    stunUrlsInput.value = String(legacyStun).split(/[,\n]/).map(function (s) { return s.trim(); })
      .filter(Boolean).join("\n");
  }

  function currentIcePrefs() {
    return {
      stunText: stunUrlsInput.value,
      turnUrlsText: turnUrlsInput.value,
      turnUsername: turnUsernameInput.value,
      turnCredential: turnCredentialInput.value,
      sendIceServers: sendIceServersInput.checked
    };
  }

  function saveIcePrefs() {
    L.saveIcePrefs(ICE_STORAGE_KEY, currentIcePrefs());
  }
  saveIcePrefs(); // 首次打开也落盘，保证 localStorage 里始终有完整配置

  [stunUrlsInput, turnUrlsInput, turnUsernameInput, turnCredentialInput].forEach(function (el) {
    el.addEventListener("input", saveIcePrefs);
  });
  sendIceServersInput.addEventListener("change", saveIcePrefs);
  presetNoneBtn.addEventListener("click", function () {
    stunUrlsInput.value = "";
    turnUrlsInput.value = "";
    saveIcePrefs();
    logger.sys("ICE 预设：无（仅 host candidate）");
  });
  presetCnStunBtn.addEventListener("click", function () {
    stunUrlsInput.value = L.ICE_PRESETS.cn.stun;
    saveIcePrefs();
    logger.sys("ICE 预设：国内公共 STUN（第三方公共服务，可能不可用；远程实验建议自建 STUN/TURN）");
  });
  diag.reset();

  // 假摄像头需要 localhost/127.0.0.1 安全上下文；从局域网 IP 打开观看端时，
  // 把页内链接改到本机 localhost（端口不变），避免点过去才发现摄像头被浏览器禁用。
  var fakecamLink = document.getElementById("fakecamLink");
  if (fakecamLink && location.hostname !== "localhost" && location.hostname !== "127.0.0.1") {
    fakecamLink.href = "http://localhost:" + (location.port || "80") + "/fakecam.html";
    fakecamLink.title = "假摄像头必须用 localhost 打开（安全上下文才允许网页摄像头）";
  }

  logger.sys("网页观看端已加载。默认 WS = " + L.defaultWsUrl() + "（HTTPS 同域 /mqtt；HTTP 使用 8086 端口）");
  logger.sys("MQTT 协议版本固定 3.1.1（protocolVersion=4）；信令 QoS 1、retain=false");

  startBtn.addEventListener("click", function () { startViewing(); });
  hangupBtn.addEventListener("click", function () {
    if (!state.active) return;
    logger.sys("用户点击挂断：发 bye → 关闭 PC → 退订 → 断开 MQTT");
    stopViewing({ sendBye: true, reason: "user_hangup", banner: "已挂断", bannerIsError: false });
  });
  clearLogBtn.addEventListener("click", function () { logger.clear(); });

  // URL 参数 auto=1：打开即开始观看（方便一键打开和自动化验证）。
  if (L.urlParam("auto") === "1" || L.urlParam("auto") === "true") {
    setTimeout(function () { startViewing(); }, 80);
  }

  // ---------- 步骤 1：连接 broker + 订阅 event ----------

  function startViewing() {
    if (state.active) return;

    var wsUrl = wsInput.value.trim() || L.defaultWsUrl();
    if (!/^wss?:\/\//i.test(wsUrl)) {
      if (/^[a-z][a-z0-9+.-]*:\/\//i.test(wsUrl)) {
        showError("WS 地址只支持 ws:// 或 wss://：" + wsUrl);
        return;
      }
      wsUrl = "ws://" + wsUrl;
      wsInput.value = wsUrl;
    }

    var camId = camInput.value.trim();
    if (!L.isValidCamId(camId)) {
      showError("camId 需要匹配 [a-z0-9-]{1,32}（默认 phone），当前值：" + camId);
      return;
    }

    var icePrefs = currentIcePrefs();
    var iceServers = L.buildIceServers(icePrefs);
    var sendIce = !!icePrefs.sendIceServers;
    var session = ++state.session;
    var viewerId = L.randomViewerId();

    state.active = true;
    state.wsUrl = wsUrl;
    state.camId = camId;
    state.viewerId = viewerId;
    state.iceServers = iceServers;
    state.sendIceServers = sendIce;
    state.client = null;
    state.pc = null;
    state.topicEvent = "webrtc/" + camId + "/event";
    state.offerPublished = false;
    state.pendingLocalCandidates = [];
    state.pendingRemoteCandidates = [];
    state.prevStats = null;

    viewerIdEl.textContent = viewerId;
    videoSourceEl.textContent = "camId=" + camId;
    videoEl.classList.remove("has-stream");
    placeholderEl.classList.remove("hide");
    L.setBanner(bannerEl, "");
    L.setStatus(mqttStatusEl, "连接中…", "warn");
    L.setStatus(pcStatusEl, "未开始", "");
    L.setStatus(camStateEl, "等待信令", "");
    resetStats();
    diag.reset();
    setControlsEnabled(false);
    startBtn.disabled = true;
    hangupBtn.disabled = false;

    logger.sys("开始观看：viewerId=" + viewerId + " camId=" + camId + " ws=" + wsUrl);
    logger.sys("ICE 服务器：" + L.describeIceServers(iceServers) + "；随 offer 下发 iceServers=" + sendIce);

    var clientId = "viewer-" + camId + "-" + viewerId;
    var client;
    try {
      client = window.mqtt.connect(wsUrl, L.mqttOptions(clientId, { username: mqttUsername.value, password: mqttPassword.value }));
    } catch (err) {
      failStart(session, "创建 MQTT 客户端失败：" + errText(err));
      return;
    }
    state.client = client;

    client.on("connect", function () {
      if (state.session !== session) return;
      L.setStatus(mqttStatusEl, "已连接", "ok");
      logger.sys("MQTT 已连接（clientId=" + clientId + "）");
      logger.sys("订阅 " + state.topicEvent + "（QoS 1）");
      client.subscribe(state.topicEvent, { qos: 1 }, function (err, granted) {
        if (state.session !== session) return;
        if (err) {
          failStart(session, "订阅 " + state.topicEvent + " 失败：" + errText(err));
          return;
        }
        if (granted && granted.some(function (g) { return g.qos === 128; })) {
          failStart(session, "订阅被 broker 拒绝（SUBACK 0x80）：" + state.topicEvent);
          return;
        }
        var qos = granted && granted[0] ? granted[0].qos : 1;
        logger.sys("已订阅 " + state.topicEvent + "（授予 QoS " + qos + "）");
        // 步骤 2~3：订阅成功后创建 PC 并发 offer。
        startPeer(session);
      });
    });

    client.on("message", function (topic, payload) {
      if (state.session !== session) return;
      onMessage(topic, payload);
    });

    client.on("error", function (err) {
      if (state.session !== session) return;
      var authError = L.mqttAuthError(err);
      if (authError) {
        failStart(session, authError);
        L.setStatus(mqttStatusEl, authError, "bad");
        return;
      }
      logger.err("MQTT 错误：" + errText(err));
      L.setStatus(mqttStatusEl, "错误", "bad");
      showError("MQTT 连接错误：" + errText(err) + "（检查 mqttd 是否启用了 -ws-addr，以及 WS 地址/防火墙）");
    });

    client.on("close", function () {
      if (state.session !== session) return;
      if (state.active) {
        L.setStatus(mqttStatusEl, "已断开", "bad");
        logger.warn("MQTT 连接已关闭");
      }
    });
  }

  // ---------- 步骤 2~3：建 PC、加 recvonly transceiver、发 offer ----------

  async function startPeer(session) {
    if (state.session !== session) return;

    // 观看端始终用本页配置的 ICE 服务器建 PC（默认空 = 只用 host candidate）。
    var iceServers = state.iceServers || [];
    var pc;
    try {
      pc = new RTCPeerConnection({ iceServers: iceServers });
    } catch (err) {
      failStart(session, "创建 RTCPeerConnection 失败（检查 ICE 服务器配置）：" + errText(err));
      return;
    }
    state.pc = pc;
    L.setStatus(pcStatusEl, "新建", "warn");
    logger.sys("创建 RTCPeerConnection，iceServers=" + L.describeIceServers(iceServers));
    diag.recordIceState(pc.iceConnectionState || "new");

    // 步骤 2：两个 transceiver，方向都是 recvonly。
    pc.addTransceiver("video", { direction: "recvonly" });
    pc.addTransceiver("audio", { direction: "recvonly" });
    logger.sys("已添加 transceiver：video recvonly + audio recvonly");

    // 步骤 3 的 trickle ICE：每产生一个本地候选就发一条 candidate 到 cmd 主题。
    pc.onicecandidate = function (ev) {
      if (state.pc !== pc) return;
      if (!ev.candidate) {
        logger.sys("本地 ICE 候选收集结束（candidate 为空字符串，按协议不必发送）");
        return;
      }
      diag.addLocal(ev.candidate.candidate);
      var msg = {
        v: 1,
        type: "candidate",
        from: state.viewerId,
        to: state.camId,
        candidate: ev.candidate.candidate,
        sdpMid: ev.candidate.sdpMid,
        sdpMLineIndex: ev.candidate.sdpMLineIndex
      };
      if (!state.offerPublished) {
        // offer 还没发布，先缓存；发完 offer 再按顺序发，避免摄像头端在收到 offer 前收到候选。
        state.pendingLocalCandidates.push(msg);
        logger.sys("offer 尚未发出，先缓存本地候选");
        return;
      }
      sendToCmd(msg).catch(function (err) {
        if (state.session === session) logger.err("发送 candidate 失败：" + errText(err));
      });
    };

    // 步骤 5：ontrack 拿到流就播放。
    pc.ontrack = function (ev) {
      if (state.pc !== pc) return;
      logger.sys("ontrack：收到远端 " + ev.track.kind + " 轨道（id=" + ev.track.id + "）");
      var stream = (ev.streams && ev.streams[0]) ? ev.streams[0] : new MediaStream([ev.track]);
      videoEl.srcObject = stream;
      videoEl.classList.add("has-stream");
      placeholderEl.classList.add("hide");
      videoSourceEl.textContent = "camId=" + state.camId + " · WebRTC 直连";
      schedulePlay(pc);
    };

    pc.onconnectionstatechange = function () {
      if (state.pc !== pc) return;
      logger.sys("PC connectionState=" + pc.connectionState);
      updatePcStatus(pc);
    };
    pc.oniceconnectionstatechange = function () {
      if (state.pc !== pc) return;
      logger.sys("ICE connectionState=" + pc.iceConnectionState);
      diag.recordIceState(pc.iceConnectionState);
      updatePcStatus(pc);
    };

    try {
      var offer = await pc.createOffer();
      if (state.pc !== pc || state.session !== session) return;
      await pc.setLocalDescription(offer);
      if (state.pc !== pc || state.session !== session) return;

      var offerMsg = {
        v: 1,
        type: "offer",
        from: state.viewerId,
        sdp: pc.localDescription.sdp
      };
      // 协议补充：可选的 iceServers 字段（向后兼容；摄像头端开关打开时用这份配置）。
      if (state.sendIceServers) offerMsg.iceServers = state.iceServers;
      logger.tx("offer → webrtc/" + state.camId + "/cmd " + L.formatSignal(offerMsg));
      await L.publishSignal(state.client, "webrtc/" + state.camId + "/cmd", offerMsg);
      if (state.pc !== pc || state.session !== session) return;

      state.offerPublished = true;
      logger.sys("offer 已发布（QoS 1）；发送缓存的本地 candidate 共 " + state.pendingLocalCandidates.length + " 条");
      var pending = state.pendingLocalCandidates.splice(0);
      for (var i = 0; i < pending.length; i++) {
        sendToCmd(pending[i]).catch(function (err) {
          if (state.session === session) logger.err("发送 candidate 失败：" + errText(err));
        });
      }
      startStatsTimer(pc, session);
    } catch (err) {
      if (state.pc !== pc || state.session !== session) return;
      failStart(session, "创建/发送 offer 失败：" + errText(err));
    }
  }

  // ---------- 步骤 4：处理摄像头端回来的信令 ----------

  function onMessage(topic, payload) {
    var text = L.decodePayload(payload);
    var msg = L.parseSignal(text);
    if (!msg) {
      logger.warn("收到非 JSON 信令（topic=" + topic + "）：" + text.slice(0, 120));
      return;
    }

    // 合同：观看端只处理 to 等于自己 viewerId 的消息，bye/state 也遵守。
    if (msg.to !== state.viewerId) {
      logger.rx("忽略（to=" + (msg.to || "空") + " 不是本观看端） " + L.formatSignal(msg));
      return;
    }
    logger.rx(msg.type + " ← " + topic + " " + L.formatSignal(msg));

    if (msg.v !== 1 || typeof msg.type !== "string") {
      logger.warn("信令缺少 v=1 或 type，已忽略");
      return;
    }
    if (msg.from !== state.camId) {
      logger.warn("信令 from=" + msg.from + " 与 camId=" + state.camId + " 不一致，已忽略");
      return;
    }

    if (msg.type === "answer") {
      handleAnswer(msg);
    } else if (msg.type === "candidate") {
      handleRemoteCandidate(msg);
    } else if (msg.type === "state") {
      handleCameraState(msg);
    } else if (msg.type === "bye") {
      handleRemoteBye(msg);
    } else {
      logger.warn("未知信令类型：" + msg.type);
    }
  }

  async function handleAnswer(msg) {
    var pc = state.pc;
    if (!pc) {
      logger.warn("收到 answer，但本端 RTCPeerConnection 尚未创建");
      return;
    }
    if (typeof msg.sdp !== "string" || !msg.sdp) {
      logger.warn("answer 缺少 sdp，已忽略");
      return;
    }
    try {
      await pc.setRemoteDescription({ type: "answer", sdp: msg.sdp });
      if (state.pc !== pc) return;
      logger.sys("setRemoteDescription(answer) 成功");
      await flushRemoteCandidates(pc);
    } catch (err) {
      if (state.pc !== pc) return;
      logger.err("setRemoteDescription(answer) 失败：" + errText(err));
      L.setBanner(bannerEl, "setRemoteDescription(answer) 失败：" + errText(err), true);
    }
  }

  async function handleRemoteCandidate(msg) {
    var pc = state.pc;
    if (!pc) return;
    if (msg.candidate === "") {
      // 空字符串表示对端候选收集结束；按协议可以不处理。
      logger.sys("摄像头端候选收集结束（candidate 为空字符串）");
      return;
    }
    diag.addRemote(msg.candidate);
    var cand = {
      candidate: msg.candidate,
      sdpMid: (msg.sdpMid === undefined ? null : msg.sdpMid),
      sdpMLineIndex: msg.sdpMLineIndex
    };
    if (!pc.remoteDescription || !pc.remoteDescription.type) {
      // 候选可能比 answer 先到：缓存，等 setRemoteDescription 后再加。
      state.pendingRemoteCandidates.push(cand);
      logger.sys("answer 尚未处理，缓存远端 candidate 共 " + state.pendingRemoteCandidates.length + " 条");
      return;
    }
    try {
      await pc.addIceCandidate(cand);
      if (state.pc === pc) logger.sys("addIceCandidate 成功");
    } catch (err) {
      if (state.pc === pc) logger.err("addIceCandidate 失败：" + errText(err));
    }
  }

  async function flushRemoteCandidates(pc) {
    var list = state.pendingRemoteCandidates.splice(0);
    if (!list.length) return;
    logger.sys("开始补加缓存的远端 candidate：" + list.length + " 条");
    for (var i = 0; i < list.length; i++) {
      try {
        await pc.addIceCandidate(list[i]);
      } catch (err) {
        if (state.pc !== pc) return;
        logger.err("addIceCandidate（缓存）失败：" + errText(err));
      }
    }
  }

  function handleCameraState(msg) {
    var labels = { connecting: "连接中", connected: "已连接", closed: "已关闭", error: "错误" };
    var text = labels[msg.value] || String(msg.value);
    if (msg.detail) text += "（" + msg.detail + "）";
    var level = msg.value === "connected" ? "ok" : (msg.value === "error" ? "bad" : (msg.value === "connecting" ? "warn" : ""));
    L.setStatus(camStateEl, text, level);
    logger.sys("摄像头端 state=" + msg.value + (msg.detail ? " detail=" + msg.detail : ""));
  }

  // 音频和视频 track 会先后触发 ontrack；合并成一次 play() 调用，避免第一次 play()
  // 被第二次打断（AbortError），也避免自动播放兜底逻辑互相竞争。
  function schedulePlay(pc) {
    if (state.playTimer !== null) clearTimeout(state.playTimer);
    state.playTimer = setTimeout(function () {
      state.playTimer = null;
      if (state.pc === pc) playRemoteVideo(pc);
    }, 80);
  }

  // 自动播放策略：有用户手势（手动点「开始观看」）时可直接带声音播放；auto=1 没有手势时
  // 浏览器可能拦截带声音播放，兜底自动静音让画面先出来，并提示点视频控件取消静音。
  function playRemoteVideo(pc) {
    var playResult = videoEl.play();
    if (!playResult || !playResult.then) return;
    playResult.then(function () {
      if (state.pc !== pc) return;
      // 只清掉「完全播不了」的提示，保留「已自动静音播放」的说明。
      if (bannerEl.textContent.indexOf("阻止了自动播放") >= 0) L.setBanner(bannerEl, "");
    }).catch(function (err) {
      if (state.pc !== pc) return;
      if (err && err.name === "AbortError") return; // 被下一次 play() 打断，正常
      if (err && err.name === "NotAllowedError") {
        // auto=1 打开时没有用户手势，带声音自动播放可能被拦截：自动静音兜底，先让画面出来。
        videoEl.muted = true;
        var retry = videoEl.play();
        if (retry && retry.then) {
          retry.then(function () {
            if (state.pc !== pc) return;
            logger.warn("浏览器拦截了带声音自动播放：已自动静音播放（点视频控件取消静音）");
            L.setBanner(bannerEl, "浏览器拦截了带声音自动播放：已自动静音播放，点视频控件可取消静音。", false);
          }).catch(function () {
            if (state.pc !== pc) return;
            logger.warn("自动播放仍被拦截，请点视频上的播放按钮");
            L.setBanner(bannerEl, "浏览器阻止了自动播放：请点视频上的播放按钮开始播放。", false);
          });
        }
        return;
      }
      logger.warn("自动播放被浏览器拦截：" + errText(err) + "，请点视频上的播放按钮");
      L.setBanner(bannerEl, "浏览器阻止了自动播放：请点视频上的播放按钮开始播放。", false);
    });
  }

  function handleRemoteBye(msg) {
    var text;
    if (msg.reason === "replaced") {
      text = "已被新观看端替换";
    } else if (msg.reason === "camera_stopped") {
      text = "摄像头端已停止直播";
    } else {
      text = "摄像头端结束了会话" + (msg.reason ? "（reason=" + msg.reason + "）" : "");
    }
    logger.warn("收到 bye：reason=" + (msg.reason || "无") + " → " + text);
    stopViewing({
      sendBye: false,
      banner: text,
      bannerIsError: msg.reason !== "replaced"
    });
  }

  // ---------- 步骤 5：挂断 / 清理 ----------

  function stopViewing(opts) {
    opts = opts || {};
    var client = state.client;
    var camId = state.camId;
    var viewerId = state.viewerId;
    var topicEvent = state.topicEvent;

    state.active = false;
    state.session++; // 让还在路上的异步回调 / 定时器全部失效
    state.client = null;

    cleanupPeer();
    setControlsEnabled(true);
    startBtn.disabled = false;
    hangupBtn.disabled = true;
    resetStats();
    videoEl.classList.remove("has-stream");
    placeholderEl.classList.remove("hide");
    videoSourceEl.textContent = "camId=" + (camId || "—");
    L.setStatus(pcStatusEl, "已关闭", "");
    L.setStatus(camStateEl, "—", "");
    L.setStatus(mqttStatusEl, "已断开", "");
    if (opts.banner) L.setBanner(bannerEl, opts.banner, !!opts.bannerIsError);
    else L.setBanner(bannerEl, "");

    if (!client) return;

    // 异步收尾：先发 bye（QoS 1），再退订 event，最后断开 MQTT。
    (async function () {
      if (opts.sendBye && client.connected) {
        var byeMsg = {
          v: 1,
          type: "bye",
          from: viewerId,
          to: camId,
          reason: opts.reason || "user_hangup"
        };
        logger.tx("bye → webrtc/" + camId + "/cmd " + L.formatSignal(byeMsg));
        try {
          await promiseWithTimeout(L.publishSignal(client, "webrtc/" + camId + "/cmd", byeMsg), 800, "发送 bye 超时");
          logger.sys("bye 已发布（QoS 1）");
        } catch (err) {
          logger.warn("发送 bye 失败/超时：" + errText(err));
        }
      }

      var ended = false;
      function finish() {
        if (ended) return;
        ended = true;
        try { client.end(true); } catch (err) { /* ignore */ }
      }
      if (client.connected) {
        logger.sys("退订 " + topicEvent);
        client.unsubscribe(topicEvent, function () {
          logger.sys("已退订 " + topicEvent + "，断开 MQTT");
          finish();
        });
        setTimeout(finish, 600);
      } else {
        finish();
      }
    })();
  }

  function cleanupPeer() {
    if (state.statsTimer !== null) {
      clearInterval(state.statsTimer);
      state.statsTimer = null;
    }
    state.prevStats = null;
    if (state.playTimer !== null) {
      clearTimeout(state.playTimer);
      state.playTimer = null;
    }
    state.offerPublished = false;
    state.pendingLocalCandidates = [];
    state.pendingRemoteCandidates = [];

    var pc = state.pc;
    state.pc = null;
    if (pc) {
      pc.onicecandidate = null;
      pc.ontrack = null;
      pc.onconnectionstatechange = null;
      pc.oniceconnectionstatechange = null;
      try { pc.close(); } catch (err) { /* ignore */ }
    }
    if (videoEl.srcObject) {
      try {
        videoEl.srcObject.getTracks().forEach(function (t) { t.stop(); });
      } catch (err) { /* ignore */ }
      videoEl.srcObject = null;
    }
  }

  function failStart(session, message) {
    if (state.session !== session) return;
    logger.err(message);
    L.setBanner(bannerEl, message, true);
    stopViewing({ sendBye: false, banner: message, bannerIsError: true });
  }

  // ---------- getStats 面板（每 2 秒） ----------

  function startStatsTimer(pc, session) {
    if (state.statsTimer !== null) clearInterval(state.statsTimer);
    pollStats(pc, session);
    state.statsTimer = setInterval(function () { pollStats(pc, session); }, 2000);
  }

  async function pollStats(pc, session) {
    if (state.pc !== pc || state.session !== session) return;
    var report;
    try {
      report = await pc.getStats();
    } catch (err) {
      return;
    }
    if (state.pc !== pc || state.session !== session) return;

    // 先更新选中候选对 / RTT / 结论（不依赖视频入站是否存在）
    diag.updateSelectedPair(L.extractSelectedPair(report));

    var videoInbound = null;
    report.forEach(function (r) {
      if (r.type === "inbound-rtp" && (r.kind === "video" || r.mediaType === "video")) videoInbound = r;
    });
    if (!videoInbound) return;

    var now = (typeof performance !== "undefined" && performance.now) ? performance.now() : Date.now();
    var framesReceived = numOr(videoInbound.framesReceived, 0);
    var framesDecoded = numOr(videoInbound.framesDecoded, 0);
    var fps = null;
    if (typeof videoInbound.framesPerSecond === "number" && videoInbound.framesPerSecond > 0) {
      fps = videoInbound.framesPerSecond;
    }
    if (state.prevStats && now > state.prevStats.ts) {
      var dt = (now - state.prevStats.ts) / 1000;
      if (dt > 0.2) {
        var computed = (framesDecoded - state.prevStats.framesDecoded) / dt;
        if (fps === null || fps === 0) fps = computed;
      }
    }
    state.prevStats = { ts: now, framesDecoded: framesDecoded };

    $("statFramesReceived").textContent = String(framesReceived);
    $("statFramesDecoded").textContent = String(framesDecoded);
    $("statFps").textContent = fps === null ? "—" : fps.toFixed(1);
    var width = numOr(videoInbound.frameWidth, 0);
    var height = numOr(videoInbound.frameHeight, 0);
    $("statResolution").textContent = (width > 0 && height > 0) ? (width + "×" + height) : "—";
    $("statPacketsLost").textContent = String(numOr(videoInbound.packetsLost, 0));
    $("statBytes").textContent = formatBytes(numOr(videoInbound.bytesReceived, 0));
  }

  function resetStats() {
    ["statFramesReceived", "statFramesDecoded", "statFps", "statResolution", "statPacketsLost", "statBytes"].forEach(function (id) {
      $(id).textContent = "—";
    });
  }

  // ---------- 小工具 ----------

  function sendToCmd(msg) {
    var client = state.client;
    var topic = "webrtc/" + state.camId + "/cmd";
    logger.tx(msg.type + " → " + topic + " " + L.formatSignal(msg));
    return L.publishSignal(client, topic, msg);
  }

  function updatePcStatus(pc) {
    var cs = pc.connectionState || "";
    var ice = pc.iceConnectionState || "";
    var labels = {
      new: "新建",
      connecting: "连接中",
      connected: "已连接",
      disconnected: "已断开",
      failed: "失败",
      closed: "已关闭"
    };
    var text = labels[cs] || cs || "未知";
    if (cs === "new" && ice === "checking") text = "连接中（ICE checking）";
    var level = "";
    if (cs === "connected") level = "ok";
    else if (cs === "failed") level = "bad";
    else if (cs === "connecting" || cs === "new") level = "warn";
    else if (cs === "disconnected") level = "bad";
    L.setStatus(pcStatusEl, text, level);
  }

  function setControlsEnabled(enabled) {
    wsInput.disabled = !enabled;
    mqttUsername.disabled = !enabled;
    mqttPassword.disabled = !enabled;
    camInput.disabled = !enabled;
    stunUrlsInput.disabled = !enabled;
    turnUrlsInput.disabled = !enabled;
    turnUsernameInput.disabled = !enabled;
    turnCredentialInput.disabled = !enabled;
    sendIceServersInput.disabled = !enabled;
    presetNoneBtn.disabled = !enabled;
    presetCnStunBtn.disabled = !enabled;
  }

  function showError(message) {
    logger.err(message);
    L.setBanner(bannerEl, message, true);
  }

  function errText(err) {
    if (!err) return "未知错误";
    return err.message ? err.message : String(err);
  }

  function numOr(v, fallback) {
    return (typeof v === "number" && isFinite(v)) ? v : fallback;
  }

  function formatBytes(n) {
    if (!n) return "0 B";
    if (n < 1024) return n + " B";
    if (n < 1024 * 1024) return (n / 1024).toFixed(1) + " KB";
    return (n / 1024 / 1024).toFixed(2) + " MB";
  }

  function promiseWithTimeout(promise, ms, message) {
    return Promise.race([
      promise,
      new Promise(function (_, reject) { setTimeout(function () { reject(new Error(message)); }, ms); })
    ]);
  }
})();
