// fakecam.js —— 假摄像头（开发 / 测试用摄像头端）：用 Mac 网页摄像头扮演手机。
//
// 严格对应信令协议（摄像头端步骤 1~4）：
//   1. 打开「开始直播」开关：采集（理想 1280×720@30fps，麦克风按开关）、本地预览、
//      订阅 webrtc/{camId}/cmd（QoS 1）。
//   2. 收到 offer：若已有观看端，先给它发 bye（reason=replaced）并关闭旧 PC；
//      新建 PC，加视频轨道（麦克风开着时加音频轨道），setRemoteDescription(offer) →
//      createAnswer → setLocalDescription → 发 answer → trickle candidate；
//      发 state=connecting，ICE 连上后发 state=connected，失败/关闭发 state=closed|error。
//   3. 收到 candidate（to 是 camId）→ addIceCandidate；收到 bye → 关 PC。
//   4. 关闭「开始直播」开关：给当前观看端发 bye，退订，停止采集，释放 PC。
// 所有信令 retain=false；摄像头端 from 固定用 camId。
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
  var useOfferIceInput = $("useOfferIce");
  var presetNoneBtn = $("presetNoneBtn");
  var presetCnStunBtn = $("presetCnStunBtn");
  var liveToggle = $("liveToggle");
  var micToggle = $("micToggle");
  var bannerEl = $("banner");
  var mqttStatusEl = $("mqttStatus");
  var pcStatusEl = $("pcStatus");
  var viewerStateEl = $("viewerState");
  var trackStateEl = $("trackState");
  var localVideo = $("localVideo");
  var placeholderEl = $("videoPlaceholder");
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
  var ICE_STORAGE_KEY = "mqttlab.ice.fakecam.v1";

  var cam = {
    active: false,
    starting: false,
    session: 0,
    wsUrl: "",
    camId: "",
    mic: true,
    ownIceServers: [],
    useOfferIce: true,
    client: null,
    stream: null,
    pc: null,
    currentViewer: null,
    pendingViewer: null,
    topicCmd: "",
    topicEvent: "",
    offerSeq: 0,
    queuedCandidates: [],
    pendingLocalCandidates: [],
    answerPublished: false,
    connectingSent: false,
    pendingConnected: false,
    lastSentState: null,
    statsTimer: null
  };

  // ---------- 初始化 ----------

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

  if (L.urlParam("mic") === "0") micToggle.checked = false;

  // ICE 服务器配置（本页自己的 STUN/TURN）与「使用观看端下发的 ICE 服务器」开关，保存到 localStorage。
  var savedIce = L.loadIcePrefs(ICE_STORAGE_KEY);
  if (savedIce) {
    stunUrlsInput.value = savedIce.stunText || "";
    turnUrlsInput.value = savedIce.turnUrlsText || "";
    turnUsernameInput.value = savedIce.turnUsername || "";
    turnCredentialInput.value = savedIce.turnCredential || "";
    useOfferIceInput.checked = savedIce.useOfferIce !== false;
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
      useOfferIce: useOfferIceInput.checked
    };
  }

  function saveIcePrefs() {
    L.saveIcePrefs(ICE_STORAGE_KEY, currentIcePrefs());
  }
  saveIcePrefs(); // 首次打开也落盘，保证 localStorage 里始终有完整配置

  [stunUrlsInput, turnUrlsInput, turnUsernameInput, turnCredentialInput].forEach(function (el) {
    el.addEventListener("input", saveIcePrefs);
  });
  useOfferIceInput.addEventListener("change", saveIcePrefs);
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

  logger.sys("假摄像头已加载。默认 WS = " + L.defaultWsUrl());
  logger.sys("摄像头端：订阅 webrtc/{camId}/cmd（QoS 1）；from 固定用 camId；信令 retain=false");
  logger.sys("ICE 配置：本页=" + L.describeIceServers(L.buildIceServers(currentIcePrefs())) +
    "；使用观看端下发的 ICE 服务器=" + useOfferIceInput.checked);

  liveToggle.addEventListener("change", function () {
    if (liveToggle.checked) {
      startLive().catch(function (err) {
        logger.err("启动直播异常：" + errText(err));
        failStartLive(cam.session, "启动直播失败：" + errText(err));
      });
    } else {
      logger.sys("用户关闭「开始直播」开关：给观看端发 bye → 退订 → 停止采集 → 释放 PC");
      stopLive({ sendBye: true, reason: "camera_stopped" });
    }
  });

  clearLogBtn.addEventListener("click", function () { logger.clear(); });

  // URL 参数 auto=1：打开即开始直播（可选，方便自测；观看端 ?auto=1 是合同要求）。
  if (L.urlParam("auto") === "1" || L.urlParam("auto") === "true") {
    setTimeout(function () {
      if (!liveToggle.checked) {
        liveToggle.checked = true;
        startLive().catch(function (err) {
          logger.err("自动启动直播失败：" + errText(err));
          failStartLive(cam.session, "自动启动直播失败：" + errText(err));
        });
      }
    }, 80);
  }

  // ---------- 步骤 1：采集 + 本地预览 + 订阅 cmd ----------

  async function startLive() {
    if (cam.active || cam.starting) return;

    var wsUrl = wsInput.value.trim() || L.defaultWsUrl();
    if (!/^wss?:\/\//i.test(wsUrl)) {
      if (/^[a-z][a-z0-9+.-]*:\/\//i.test(wsUrl)) {
        failStartLive(cam.session, "WS 地址只支持 ws:// 或 wss://：" + wsUrl);
        return;
      }
      wsUrl = "ws://" + wsUrl;
      wsInput.value = wsUrl;
    }
    var camId = camInput.value.trim();
    if (!L.isValidCamId(camId)) {
      failStartLive(cam.session, "camId 需要匹配 [a-z0-9-]{1,32}（默认 phone），当前值：" + camId);
      return;
    }

    cam.starting = true;
    var session = ++cam.session;
    cam.wsUrl = wsUrl;
    cam.camId = camId;
    cam.mic = micToggle.checked;
    cam.ownIceServers = L.buildIceServers(currentIcePrefs());
    cam.useOfferIce = useOfferIceInput.checked;
    cam.topicCmd = "webrtc/" + camId + "/cmd";
    cam.topicEvent = "webrtc/" + camId + "/event";
    cam.currentViewer = null;
    cam.pendingViewer = null;
    cam.queuedCandidates = [];
    cam.pendingLocalCandidates = [];

    wsInput.disabled = true;
    mqttUsername.disabled = true;
    mqttPassword.disabled = true;
    camInput.disabled = true;
    micToggle.disabled = true;
    stunUrlsInput.disabled = true;
    turnUrlsInput.disabled = true;
    turnUsernameInput.disabled = true;
    turnCredentialInput.disabled = true;
    useOfferIceInput.disabled = true;
    presetNoneBtn.disabled = true;
    presetCnStunBtn.disabled = true;
    L.setBanner(bannerEl, "");
    L.setStatus(pcStatusEl, "未建立", "");
    L.setStatus(viewerStateEl, "—", "");
    L.setStatus(mqttStatusEl, "连接中…", "warn");

    logger.sys("开始直播：camId=" + camId + " mic=" + cam.mic + " ws=" + wsUrl);
    logger.sys("本页 ICE 服务器：" + L.describeIceServers(cam.ownIceServers) +
      "；使用观看端下发的 ICE 服务器=" + cam.useOfferIce);

    if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
      failStartLive(session, "当前页面不是安全上下文：浏览器只在 http://localhost 或 https 下开放网页摄像头。请用 http://localhost:8090/fakecam.html 打开本页。");
      return;
    }

    // 摄像头端采集：默认 1280×720@30fps（用 ideal，设备不支持时自动降级）；麦克风按开关。
    var constraints = {
      video: {
        width: { ideal: 1280 },
        height: { ideal: 720 },
        frameRate: { ideal: 30 }
      },
      audio: cam.mic ? { echoCancellation: true, noiseSuppression: true } : false
    };

    var stream;
    try {
      stream = await navigator.mediaDevices.getUserMedia(constraints);
    } catch (err) {
      if (cam.session !== session) return;
      failStartLive(session, "打开摄像头/麦克风失败：" + cameraErrorHint(err));
      return;
    }
    if (cam.session !== session) {
      // 权限弹窗期间用户已经关掉了开关
      stream.getTracks().forEach(function (t) { try { t.stop(); } catch (e) { /* ignore */ } });
      return;
    }

    cam.stream = stream;
    localVideo.srcObject = stream;
    placeholderEl.classList.add("hide");
    var playResult = localVideo.play();
    if (playResult && playResult.catch) playResult.catch(function () { /* 本地预览 muted，一般不会失败 */ });

    var vTrack = stream.getVideoTracks()[0];
    var settings = vTrack ? vTrack.getSettings() : {};
    var info = [];
    if (settings.width && settings.height) info.push(settings.width + "×" + settings.height);
    if (settings.frameRate) info.push(Math.round(settings.frameRate) + " fps");
    info.push("video=" + stream.getVideoTracks().length);
    info.push("audio=" + stream.getAudioTracks().length + (cam.mic ? "（麦克风开）" : "（麦克风关）"));
    L.setStatus(trackStateEl, info.join(" · "), "ok");
    logger.sys("本地采集已开始：" + info.join(" · ") + (vTrack && vTrack.label ? "，设备=" + vTrack.label : ""));

    // 连 broker + 订阅 webrtc/{camId}/cmd（QoS 1）。
    var clientId = "fakecam-" + camId + "-" + L.randomHex(4);
    var client;
    try {
      client = window.mqtt.connect(wsUrl, L.mqttOptions(clientId, { username: mqttUsername.value, password: mqttPassword.value }));
    } catch (err) {
      failStartLive(session, "创建 MQTT 客户端失败：" + errText(err));
      return;
    }
    cam.client = client;

    client.on("connect", function () {
      if (cam.session !== session) return;
      L.setStatus(mqttStatusEl, "已连接", "ok");
      logger.sys("MQTT 已连接（clientId=" + clientId + "）");
      logger.sys("订阅 " + cam.topicCmd + "（QoS 1）");
      client.subscribe(cam.topicCmd, { qos: 1 }, function (err, granted) {
        if (cam.session !== session) return;
        if (err) {
          failStartLive(session, "订阅 " + cam.topicCmd + " 失败：" + errText(err));
          return;
        }
        if (granted && granted.some(function (g) { return g.qos === 128; })) {
          failStartLive(session, "订阅被 broker 拒绝（SUBACK 0x80）：" + cam.topicCmd);
          return;
        }
        var qos = granted && granted[0] ? granted[0].qos : 1;
        logger.sys("已订阅 " + cam.topicCmd + "（授予 QoS " + qos + "），等待 offer");
        cam.active = true;
        cam.starting = false;
        liveToggle.checked = true;
        micToggle.disabled = true;
        L.setStatus(viewerStateEl, "等待 offer", "warn");
        logger.sys("直播已就绪：等待观看端 offer（同一时刻只支持一个观看端，新 offer 会替换旧的）");
      });
    });

    client.on("message", function (topic, payload) {
      if (cam.session !== session) return;
      onCameraMessage(topic, payload);
    });

    client.on("error", function (err) {
      if (cam.session !== session) return;
      var authError = L.mqttAuthError(err);
      if (authError) {
        failStartLive(session, authError);
        L.setStatus(mqttStatusEl, authError, "bad");
        return;
      }
      logger.err("MQTT 错误：" + errText(err));
      L.setStatus(mqttStatusEl, "错误", "bad");
      if (!cam.active && cam.starting) {
        failStartLive(session, "MQTT 连接错误：" + errText(err) + "（检查 mqttd 是否启用了 -ws-addr，以及 WS 地址/防火墙）");
      } else {
        L.setBanner(bannerEl, "MQTT 连接错误：" + errText(err), true);
      }
    });

    client.on("close", function () {
      if (cam.session !== session) return;
      if (cam.active) {
        L.setStatus(mqttStatusEl, "已断开", "bad");
        logger.warn("MQTT 连接已关闭（摄像头端）");
      }
    });
  }

  // ---------- 步骤 2~3：处理观看端信令 ----------

  function onCameraMessage(topic, payload) {
    var text = L.decodePayload(payload);
    var msg = L.parseSignal(text);
    if (!msg) {
      logger.warn("收到非 JSON 信令（topic=" + topic + "）：" + text.slice(0, 120));
      return;
    }
    if (msg.type === "offer") {
      // offer 合同里没有 to（由 event/cmd 主题区分方向），from 是 viewerId。
      if (msg.v !== 1 || typeof msg.from !== "string" || !msg.from || typeof msg.sdp !== "string" || !msg.sdp) {
        logger.warn("offer 格式不符合协议（缺少 v/from/sdp），已忽略");
        return;
      }
      logger.rx("offer ← " + topic + " " + L.formatSignal(msg));
      handleOffer(msg);
      return;
    }

    // candidate / bye 的 to 应该是 camId；只处理发给本摄像头的消息。
    if (msg.to !== cam.camId) {
      logger.rx("忽略（to=" + (msg.to || "空") + " 不是本 camId=" + cam.camId + "） " + L.formatSignal(msg));
      return;
    }
    logger.rx(msg.type + " ← " + topic + " " + L.formatSignal(msg));

    if (msg.v !== 1 || typeof msg.type !== "string") {
      logger.warn("信令缺少 v=1 或 type，已忽略");
      return;
    }
    if (msg.type === "candidate") {
      handleViewerCandidate(msg);
    } else if (msg.type === "bye") {
      handleViewerBye(msg);
    } else {
      logger.warn("未知信令类型：" + msg.type);
    }
  }

  async function handleOffer(msg) {
    if (!cam.active || !cam.stream) {
      logger.warn("收到 offer 但直播未就绪，已忽略");
      return;
    }
    var mySeq = ++cam.offerSeq;
    var viewerId = msg.from;
    cam.pendingViewer = viewerId;
    // 只保留新观看端提前到达的候选，丢掉旧观看端的残留。
    cam.queuedCandidates = cam.queuedCandidates.filter(function (c) { return c.from === viewerId; });

    var oldViewer = cam.currentViewer;
    if (oldViewer) {
      logger.sys("已有观看端 " + oldViewer + "：先给它发 bye（reason=replaced）并关闭旧 PC");
      var byeMsg = {
        v: 1,
        type: "bye",
        from: cam.camId,
        to: oldViewer,
        reason: "replaced"
      };
      var byeDone = publishMsg(cam.client, cam.topicEvent, byeMsg).catch(function (err) {
        logger.warn("发送 bye(replaced) 失败：" + errText(err));
      });
      detachAndClosePc();
      await byeDone;
      if (cam.offerSeq !== mySeq || !cam.active) return;
    }
    if (cam.offerSeq !== mySeq || !cam.active) return;

    // 协议补充：offer 带 iceServers 且本页开关打开 → 本次会话用观看端下发的；否则用本页配置。
    var offerIce = L.sanitizeIceServers(msg.iceServers);
    var useOfferIce = cam.useOfferIce && offerIce !== null;
    var iceServers = useOfferIce ? offerIce : cam.ownIceServers;
    var iceSource = useOfferIce ? "观看端下发 offer.iceServers" : "本页 ICE 配置";
    await createPeerForViewer(viewerId, msg.sdp, mySeq, iceServers, iceSource);
  }

  async function createPeerForViewer(viewerId, offerSdp, seq, iceServers, iceSource) {
    var stream = cam.stream;
    if (!stream) return;

    var pc;
    try {
      pc = new RTCPeerConnection({ iceServers: iceServers || [] });
    } catch (err) {
      logger.err("创建 RTCPeerConnection 失败（检查 ICE 服务器配置）：" + errText(err));
      L.setStatus(pcStatusEl, "失败", "bad");
      return;
    }
    cam.pc = pc;
    cam.currentViewer = viewerId;
    L.setStatus(viewerStateEl, viewerId, "warn");
    cam.answerPublished = false;
    cam.connectingSent = false;
    cam.pendingConnected = false;
    cam.lastSentState = null;
    cam.pendingLocalCandidates = [];
    diag.reset();
    updatePcStatusUi(pc);
    diag.recordIceState(pc.iceConnectionState || "new");
    logger.sys("为观看端 " + viewerId + " 创建 RTCPeerConnection；ICE 服务器来源：" + iceSource +
      " → " + L.describeIceServers(iceServers || []));
    startCameraStatsTimer(pc, seq);

    // 加轨道：视频必加；麦克风开着时加音频轨道。
    var videoTracks = stream.getVideoTracks();
    videoTracks.forEach(function (t) { pc.addTrack(t, stream); });
    var audioTracks = cam.mic ? stream.getAudioTracks() : [];
    audioTracks.forEach(function (t) { pc.addTrack(t, stream); });
    logger.sys("已加入轨道：video=" + videoTracks.length + " audio=" + audioTracks.length +
      (cam.mic ? "（麦克风开）" : "（麦克风关）"));

    pc.onicecandidate = function (ev) {
      if (cam.pc !== pc) return;
      if (!ev.candidate) {
        logger.sys("本地 ICE 候选收集结束（candidate 为空字符串，按协议不必发送）");
        return;
      }
      diag.addLocal(ev.candidate.candidate);
      var cmsg = {
        v: 1,
        type: "candidate",
        from: cam.camId,
        to: viewerId,
        candidate: ev.candidate.candidate,
        sdpMid: ev.candidate.sdpMid,
        sdpMLineIndex: ev.candidate.sdpMLineIndex
      };
      if (!cam.answerPublished) {
        cam.pendingLocalCandidates.push(cmsg);
        logger.sys("answer 尚未发出，先缓存本地候选");
        return;
      }
      sendToEvent(cmsg).catch(function (err) {
        if (cam.pc === pc) logger.err("发送 candidate 失败：" + errText(err));
      });
    };

    pc.onconnectionstatechange = function () { handlePcStateChange(pc); };
    pc.oniceconnectionstatechange = function () { handlePcStateChange(pc); };

    try {
      await pc.setRemoteDescription({ type: "offer", sdp: offerSdp });
      if (cam.pc !== pc || cam.offerSeq !== seq) return;
      logger.sys("setRemoteDescription(offer) 成功");

      await flushQueuedCandidates(pc, viewerId, seq);
      if (cam.pc !== pc || cam.offerSeq !== seq) return;

      var answer = await pc.createAnswer();
      if (cam.pc !== pc || cam.offerSeq !== seq) return;
      await pc.setLocalDescription(answer);
      if (cam.pc !== pc || cam.offerSeq !== seq) return;

      var answerMsg = {
        v: 1,
        type: "answer",
        from: cam.camId,
        to: viewerId,
        sdp: pc.localDescription.sdp
      };
      await publishMsg(cam.client, cam.topicEvent, answerMsg);
      if (cam.pc !== pc || cam.offerSeq !== seq) return;

      cam.answerPublished = true;

      // trickle ICE：answer 已发出，把缓存的本地候选按顺序发出去。
      var pending = cam.pendingLocalCandidates.splice(0);
      if (pending.length) logger.sys("发送缓存的本地 candidate 共 " + pending.length + " 条");
      for (var i = 0; i < pending.length; i++) {
        sendToEvent(pending[i]).catch(function (err) {
          if (cam.pc === pc) logger.err("发送 candidate 失败：" + errText(err));
        });
      }

      // 合同：发 answer 后发 state=connecting，ICE 连上后发 state=connected。
      cam.connectingSent = true;
      emitState(pc, "connecting");
      if (cam.pendingConnected ||
          pc.iceConnectionState === "connected" || pc.iceConnectionState === "completed" ||
          pc.connectionState === "connected") {
        cam.pendingConnected = false;
        emitState(pc, "connected");
      }
      cam.pendingViewer = null;
    } catch (err) {
      if (cam.pc !== pc) return;
      logger.err("处理 offer 失败：" + errText(err));
      emitState(pc, "error", "offer/answer 失败: " + errText(err));
      detachAndClosePc();
      cam.pendingViewer = null;
      cam.queuedCandidates = [];
      L.setStatus(pcStatusEl, "失败", "bad");
      L.setStatus(viewerStateEl, "等待 offer", "warn");
    }
  }

  async function flushQueuedCandidates(pc, viewerId, seq) {
    var mine = cam.queuedCandidates.filter(function (c) { return c.from === viewerId; });
    cam.queuedCandidates = cam.queuedCandidates.filter(function (c) { return c.from !== viewerId; });
    if (!mine.length) return;
    logger.sys("补加提前到达的观看端 candidate 共 " + mine.length + " 条");
    for (var i = 0; i < mine.length; i++) {
      try {
        await pc.addIceCandidate(mine[i].cand);
      } catch (err) {
        if (cam.pc !== pc || cam.offerSeq !== seq) return;
        logger.err("addIceCandidate（缓存）失败：" + errText(err));
      }
    }
  }

  function handleViewerCandidate(msg) {
    if (msg.from !== cam.currentViewer && msg.from !== cam.pendingViewer) {
      logger.warn("忽略 candidate：from=" + msg.from + " 不是当前/待处理观看端");
      return;
    }
    if (msg.candidate === "") {
      logger.sys("观看端候选收集结束（candidate 为空字符串）");
      return;
    }
    diag.addRemote(msg.candidate);
    var cand = {
      candidate: msg.candidate,
      sdpMid: (msg.sdpMid === undefined ? null : msg.sdpMid),
      sdpMLineIndex: msg.sdpMLineIndex
    };
    var pc = cam.pc;
    if (pc && msg.from === cam.currentViewer && pc.remoteDescription && pc.remoteDescription.type) {
      pc.addIceCandidate(cand).then(function () {
        if (cam.pc === pc) logger.sys("addIceCandidate 成功");
      }).catch(function (err) {
        if (cam.pc === pc) logger.err("addIceCandidate 失败：" + errText(err));
      });
      return;
    }
    // offer 还没处理完或 answer 还没设好：先缓存，等 setRemoteDescription(offer) 后补加。
    cam.queuedCandidates.push({ from: msg.from, cand: cand });
    logger.sys("offer 尚未处理完，缓存观看端 candidate（from=" + msg.from + "）共 " + cam.queuedCandidates.length + " 条");
  }

  function handleViewerBye(msg) {
    if (!cam.currentViewer || msg.from !== cam.currentViewer) {
      logger.warn("忽略 bye：from=" + msg.from + " 不是当前观看端");
      return;
    }
    logger.sys("观看端 " + msg.from + " 已挂断（reason=" + (msg.reason || "无") + "）→ 关闭 PC；直播继续，等待下一个 offer");
    detachAndClosePc();
    cam.pendingViewer = null;
    cam.queuedCandidates = [];
    L.setStatus(pcStatusEl, "已关闭", "");
    L.setStatus(viewerStateEl, "等待 offer", "warn");
  }

  // ---------- PC 状态 → state 信令 ----------

  function handlePcStateChange(pc) {
    if (cam.pc !== pc) return;
    var cs = pc.connectionState || "";
    var ice = pc.iceConnectionState || "";
    logger.sys("PC connectionState=" + cs + "，ICE connectionState=" + ice);
    diag.recordIceState(ice || cs);
    updatePcStatusUi(pc);

    if (ice === "connected" || ice === "completed" || cs === "connected") {
      if (!cam.connectingSent) {
        cam.pendingConnected = true;
        return;
      }
      L.setStatus(viewerStateEl, cam.currentViewer || "—", "ok");
      emitState(pc, "connected");
    } else if (ice === "failed" || cs === "failed") {
      L.setStatus(viewerStateEl, cam.currentViewer || "—", "bad");
      emitState(pc, "error", "ice=" + ice + " pc=" + cs);
    } else if (cs === "closed" || ice === "closed") {
      emitState(pc, "closed");
    }
  }

  function emitState(pc, value, detail) {
    if (cam.pc !== pc || !cam.currentViewer) return;
    if (cam.lastSentState === value) return;
    cam.lastSentState = value;
    var msg = {
      v: 1,
      type: "state",
      from: cam.camId,
      to: cam.currentViewer,
      value: value
    };
    if (detail) msg.detail = detail;
    logger.sys("发 state=" + value + (detail ? "（" + detail + "）" : "") + " → 观看端 " + cam.currentViewer);
    sendToEvent(msg).catch(function (err) {
      logger.warn("发送 state 失败：" + errText(err));
    });
  }

  function updatePcStatusUi(pc) {
    if (!pc) {
      L.setStatus(pcStatusEl, "未建立", "");
      return;
    }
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
    else if (cs === "new" || cs === "connecting") level = "warn";
    else if (cs === "disconnected") level = "bad";
    L.setStatus(pcStatusEl, text, level);
  }

  // 摄像头端也需要定时 poll getStats 取选中候选对 / RTT / 结论（与观看端诊断字段一致）。
  function startCameraStatsTimer(pc, seq) {
    if (cam.statsTimer !== null) {
      clearInterval(cam.statsTimer);
      cam.statsTimer = null;
    }
    function poll() {
      if (cam.pc !== pc || cam.offerSeq !== seq) return;
      pc.getStats().then(function (report) {
        if (cam.pc !== pc || cam.offerSeq !== seq) return;
        diag.updateSelectedPair(L.extractSelectedPair(report));
      }).catch(function () { /* ignore */ });
    }
    poll();
    cam.statsTimer = setInterval(poll, 2000);
  }

  // 关闭 PC 并摘掉回调（主动关闭时不发 state=closed，避免给已挂断/被替换的观看端发无意义状态）。
  function detachAndClosePc() {
    if (cam.statsTimer !== null) {
      clearInterval(cam.statsTimer);
      cam.statsTimer = null;
    }
    var pc = cam.pc;
    cam.pc = null;
    if (pc) {
      pc.onicecandidate = null;
      pc.onconnectionstatechange = null;
      pc.oniceconnectionstatechange = null;
      try { pc.close(); } catch (err) { /* ignore */ }
    }
    cam.currentViewer = null;
    cam.answerPublished = false;
    cam.connectingSent = false;
    cam.pendingConnected = false;
    cam.lastSentState = null;
    cam.pendingLocalCandidates = [];
  }

  // ---------- 步骤 4：关闭直播开关 ----------

  function stopLive(opts) {
    opts = opts || {};
    var client = cam.client;
    var subTopic = cam.topicCmd;
    var pubTopic = cam.topicEvent;
    var camId = cam.camId;
    var viewer = cam.currentViewer;

    cam.active = false;
    cam.starting = false;
    cam.session++;      // 让旧连接的回调全部失效
    cam.offerSeq++;
    cam.pendingViewer = null;
    cam.queuedCandidates = [];
    cam.client = null;

    detachAndClosePc();

    var stream = cam.stream;
    cam.stream = null;
    if (stream) {
      stream.getTracks().forEach(function (t) { try { t.stop(); } catch (err) { /* ignore */ } });
      logger.sys("已停止本地采集，释放摄像头/麦克风");
    }
    if (localVideo.srcObject) localVideo.srcObject = null;
    placeholderEl.classList.remove("hide");

    liveToggle.checked = false;
    wsInput.disabled = false;
    mqttUsername.disabled = false;
    mqttPassword.disabled = false;
    camInput.disabled = false;
    micToggle.disabled = false;
    stunUrlsInput.disabled = false;
    turnUrlsInput.disabled = false;
    turnUsernameInput.disabled = false;
    turnCredentialInput.disabled = false;
    useOfferIceInput.disabled = false;
    presetNoneBtn.disabled = false;
    presetCnStunBtn.disabled = false;
    L.setStatus(mqttStatusEl, "未连接", "");
    L.setStatus(pcStatusEl, "已关闭", "");
    L.setStatus(viewerStateEl, "—", "");
    L.setStatus(trackStateEl, "未采集", "");
    if (opts.banner) L.setBanner(bannerEl, opts.banner, !!opts.bannerIsError);
    else L.setBanner(bannerEl, "");

    if (!client) return;

    // 关闭开关：给当前观看端发 bye（QoS 1）→ 退订 → 断开 MQTT。
    (async function () {
      if (opts.sendBye !== false && viewer && client.connected) {
        var byeMsg = {
          v: 1,
          type: "bye",
          from: camId,
          to: viewer,
          reason: opts.reason || "camera_stopped"
        };
        try {
          await promiseWithTimeout(publishMsg(client, pubTopic, byeMsg), 800, "发送 bye 超时");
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
        logger.sys("退订 " + subTopic);
        client.unsubscribe(subTopic, function () {
          logger.sys("已退订 " + subTopic + "，断开 MQTT");
          finish();
        });
        setTimeout(finish, 600);
      } else {
        finish();
      }
    })();
  }

  function failStartLive(session, message) {
    if (session && session !== cam.session) return;
    logger.err(message);
    stopLive({ sendBye: false, banner: message, bannerIsError: true });
  }

  // ---------- 小工具 ----------

  function sendToEvent(msg) {
    return publishMsg(cam.client, cam.topicEvent, msg);
  }

  function publishMsg(client, topic, msg) {
    logger.tx(msg.type + " → " + topic + " " + L.formatSignal(msg));
    return L.publishSignal(client, topic, msg);
  }

  function cameraErrorHint(err) {
    var name = err && err.name;
    if (name === "NotAllowedError" || name === "SecurityError") {
      return "浏览器拒绝了摄像头/麦克风权限（点地址栏左侧图标允许摄像头和麦克风，然后重新打开开关）";
    }
    if (name === "NotFoundError" || name === "DevicesNotFoundError") {
      return "没有找到摄像头或麦克风设备";
    }
    if (name === "NotReadableError" || name === "TrackStartError") {
      return "摄像头可能正被其他应用占用（关掉占用摄像头的 App 后重试）";
    }
    if (name === "OverconstrainedError") {
      return "摄像头不支持请求的分辨率/帧率（1280×720@30fps 是理想值，一般不会触发）";
    }
    if (name === "TypeError") {
      return "当前页面不是安全上下文：请用 http://localhost:8090/fakecam.html 打开";
    }
    return errText(err);
  }

  function errText(err) {
    if (!err) return "未知错误";
    return err.message ? err.message : String(err);
  }

  function promiseWithTimeout(promise, ms, message) {
    return Promise.race([
      promise,
      new Promise(function (_, reject) { setTimeout(function () { reject(new Error(message)); }, ms); })
    ]);
  }
})();
