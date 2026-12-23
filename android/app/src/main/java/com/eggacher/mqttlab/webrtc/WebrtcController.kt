package com.eggacher.mqttlab.webrtc

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.os.Handler
import android.os.Looper
import android.util.Log
import androidx.core.content.ContextCompat
import com.eggacher.mqttlab.LivePhase
import com.eggacher.mqttlab.LiveUiState
import com.eggacher.mqttlab.MqttManager
import org.webrtc.RTCStats
import org.webrtc.RTCStatsCollectorCallback
import org.webrtc.RTCStatsReport
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import org.webrtc.AudioSource
import org.webrtc.AudioTrack
import org.webrtc.Camera2Enumerator
import org.webrtc.CameraVideoCapturer
import org.webrtc.CandidatePairChangeEvent
import org.webrtc.DataChannel
import org.webrtc.DefaultVideoDecoderFactory
import org.webrtc.DefaultVideoEncoderFactory
import org.webrtc.EglBase
import org.webrtc.IceCandidate
import org.webrtc.IceCandidateErrorEvent
import org.webrtc.Logging
import org.webrtc.MediaConstraints
import org.webrtc.MediaStream
import org.webrtc.PeerConnection
import org.webrtc.PeerConnectionFactory
import org.webrtc.RtpReceiver
import org.webrtc.RtpSender
import org.webrtc.SdpObserver
import org.webrtc.SessionDescription
import org.webrtc.SurfaceTextureHelper
import org.webrtc.SurfaceViewRenderer
import org.webrtc.VideoFrame
import org.webrtc.VideoSink
import org.webrtc.VideoSource
import org.webrtc.VideoTrack
import java.nio.charset.StandardCharsets
import java.util.concurrent.atomic.AtomicInteger

/**
 * 全局共享的 EglBase：本地预览（SurfaceViewRenderer）和 libwebrtc 的视频编解码共用同一个 EGL 上下文。
 * 只在首次使用时创建，App 退出（ViewModel onCleared）时释放。
 */
object WebrtcEgl {
    @Volatile
    private var egl: EglBase? = null

    fun get(): EglBase = synchronized(this) {
        egl ?: EglBase.create().also { egl = it }
    }

    fun release() = synchronized(this) {
        try {
            egl?.release()
        } catch (t: Throwable) {
            Log.w("WebrtcEgl", "释放 EglBase 失败：${t.message}")
        }
        egl = null
    }
}

/**
 * 全局共享的 PeerConnectionFactory：旧「直播」Tab 和「P2P 直播」Tab 各自持有一个 [WebrtcController]，
 * 但底层只用同一个 factory（首次开播时初始化，App 退出时释放）。
 */
object WebrtcFactory {
    @Volatile
    private var factory: PeerConnectionFactory? = null

    fun get(context: Context): PeerConnectionFactory = synchronized(this) {
        factory ?: create(context.applicationContext).also { factory = it }
    }

    fun release() = synchronized(this) {
        try {
            factory?.dispose()
        } catch (t: Throwable) {
            Log.w("WebrtcFactory", "释放 PeerConnectionFactory 失败：${t.message}")
        }
        factory = null
    }

    private fun create(appContext: Context): PeerConnectionFactory {
        PeerConnectionFactory.initialize(
            PeerConnectionFactory.InitializationOptions.builder(appContext)
                .setEnableInternalTracer(false)
                .setFieldTrials("")
                .createInitializationOptions(),
        )
        Logging.enableLogToDebugOutput(Logging.Severity.LS_WARNING)
        val eglContext = WebrtcEgl.get().eglBaseContext
        val created = PeerConnectionFactory.builder()
            .setVideoEncoderFactory(DefaultVideoEncoderFactory(eglContext, true, true))
            .setVideoDecoderFactory(DefaultVideoDecoderFactory(eglContext))
            .createPeerConnectionFactory()
        Log.i("WebrtcFactory", "PeerConnectionFactory 已初始化（stream-webrtc-android，Unified Plan）")
        return created
    }
}

/**
 * 「直播」页的 WebRTC 摄像头端控制器：PeerConnection 生命周期 + 采集 + 预览 + 信令收发。
 *
 * 线程模型：所有 PeerConnection / 采集 / 状态修改都串行在主线程上执行
 * （HiveMQ 的入站回调、libwebrtc 的 SdpObserver / PeerConnection.Observer 回调都先 post 到主线程），
 * 避免在 libwebrtc 的 signaling 线程里重入 createAnswer/setLocalDescription 造成的卡死。
 *
 * - 信令走现有 MqttManager 的同一条 HiveMQ 连接：
 *   订阅 `webrtc/{camId}/cmd`（QoS 1，登记进订阅页列表），向 `webrtc/{camId}/event` 发布。
 *   入站消息由 MqttManager 按 `webrtc/` 前缀分发给 [onTopicMessage]，**不进**消息时间线。
 * - 媒体：libwebrtc 自带 Camera2Enumerator + CameraVideoCapturer + SurfaceTextureHelper，
 *   1280×720@30fps，默认后置摄像头；同一 Wi-Fi 只用 host candidate，不配 STUN/TURN。
 * - 单观看端：新的 offer 到达时先给旧观看端发 bye(reason=replaced) 再关旧 PC。
 */
class WebrtcController(
    context: Context,
    private val mqtt: MqttManager,
) {
    private val appContext: Context = context.applicationContext
    private val mainHandler = Handler(Looper.getMainLooper())

    private val _state = MutableStateFlow(LiveUiState())
    val state: StateFlow<LiveUiState> = _state.asStateFlow()

    private val lock = Any()

    // ---- libwebrtc 对象（主线程读写，lock 保护跨线程可见性） ----
    private var factory: PeerConnectionFactory? = null
    private var surfaceTextureHelper: SurfaceTextureHelper? = null
    private var capturer: CameraVideoCapturer? = null
    private var videoSource: VideoSource? = null
    private var videoTrack: VideoTrack? = null
    private var audioSource: AudioSource? = null
    private var audioTrack: AudioTrack? = null
    private var frameWatchSink: VideoSink? = null
    private var previewSink: PreviewSink? = null
    private var previewSinkAttached = false

    private var pc: PeerConnection? = null

    @Volatile
    private var previewRenderer: SurfaceViewRenderer? = null

    /** 当前正在服务的观看端。 */
    @Volatile
    private var currentViewerId: String? = null

    private var answerSent = false
    private var remoteDescriptionSet = false
    private var captureRunning = false
    private var iceDisconnectGeneration = 0
    private var audioAddedToPc = false
    private var micOn = false
    private var camId = WebrtcSignaling.DEFAULT_CAM_ID
    private var released = false

    /** 当前开播时传入的 ICE 配置（STUN/TURN + 是否用观看端下发的）；旧「直播」Tab 传默认值（不用 STUN/TURN）。 */
    private var activeIceConfig = IceConfig()

    private var statsPollToken = 0

    private val pendingLocalCandidates = mutableListOf<IceCandidate>()
    private val pendingRemoteCandidates = mutableListOf<IceCandidate>()

    // ------------------------------------------------------------------
    // 对外控制（主线程调用）
    // ------------------------------------------------------------------

    /**
     * 打开「开始直播」开关：初始化工厂（首次）、开始采集 + 预览、订阅 cmd 主题。
     * 未连接 broker、camId 非法或资源初始化失败时置为错误状态并返回 false。
     */
    fun start(camIdRaw: String, iceConfig: IceConfig = IceConfig()): Boolean {
        val targetCamId = camIdRaw.trim()
        if (!WebrtcSignaling.isValidCamId(targetCamId)) {
            reportError("camId 无效：需匹配 [a-z0-9-]{1,32}，例如 phone")
            return false
        }
        if (!mqtt.isConnected) {
            reportError("未连接 broker，无法开始直播（请先在「连接」页连接）")
            return false
        }
        synchronized(lock) {
            if (released) {
                reportError("WebRTC 已释放，无法开始直播")
                return false
            }
            if (_state.value.streaming) return true
            camId = targetCamId
            activeIceConfig = iceConfig
            try {
                ensureFactoryLocked()
                ensureVideoTrackLocked()
                if (micOn) {
                    if (hasPermission(Manifest.permission.RECORD_AUDIO)) {
                        ensureAudioTrackLocked()
                    } else {
                        micOn = false
                        Log.w(TAG, "未授予 RECORD_AUDIO，本次直播不带音频")
                    }
                }
                mqtt.addTopicHandler(TOPIC_PREFIX, ::onTopicMessage)
                mqtt.subscribe(WebrtcSignaling.cmdTopic(camId), SIGNAL_QOS)
                attachPreviewSinkLocked()
                startCaptureLocked()
            } catch (t: Throwable) {
                Log.e(TAG, "启动直播失败", t)
                stopMediaLocked()
                runCatching { mqtt.removeTopicHandler(TOPIC_PREFIX) }
                runCatching { mqtt.unsubscribe(WebrtcSignaling.cmdTopic(camId)) }
                reportError("启动直播失败：${t.javaClass.simpleName}: ${t.message}")
                return false
            }
            _state.update {
                it.copy(
                    streaming = true,
                    camId = camId,
                    viewerId = null,
                    phase = LivePhase.Waiting,
                    detail = "已订阅 ${WebrtcSignaling.cmdTopic(camId)}，等待观看端 offer…",
                    connectedAtMs = null,
                    micEnabled = micOn,
                    diagnostics = P2pDiagnostics(
                        iceSource = describeAppIceConfig(activeIceConfig),
                    ),
                )
            }
            Log.i(
                TAG,
                "直播已开始 camId=$camId mic=$micOn 订阅=${WebrtcSignaling.cmdTopic(camId)} ICE=${describeAppIceConfig(activeIceConfig)}",
            )
            return true
        }
    }

    /** 关闭「开始直播」开关：给当前观看端发 bye → 退订 → 停止采集 → 释放 PC。 */
    fun stop() {
        synchronized(lock) {
            val viewer = currentViewerId
            if (viewer != null) {
                sendBye(viewer, "stopped")
                Log.i(TAG, "关闭直播：向观看端 $viewer 发送 bye(stopped)")
            }
            currentViewerId = null
            runCatching { mqtt.removeTopicHandler(TOPIC_PREFIX) }
            runCatching { mqtt.unsubscribe(WebrtcSignaling.cmdTopic(camId)) }
            stopMediaLocked()
            _state.update {
                it.copy(
                    streaming = false,
                    viewerId = null,
                    phase = LivePhase.Idle,
                    detail = "已关闭直播（已退订 ${WebrtcSignaling.cmdTopic(camId)}）",
                    connectedAtMs = null,
                    micEnabled = micOn,
                    diagnostics = P2pDiagnostics(iceSource = describeAppIceConfig(activeIceConfig)),
                )
            }
            Log.i(TAG, "直播已停止 camId=$camId")
        }
    }

    /** 麦克风开关：开播前决定 offer 里是否加音频轨道；观看中切换则 enable/disable 音轨。 */
    fun setMicEnabled(on: Boolean) {
        synchronized(lock) {
            if (on && !hasPermission(Manifest.permission.RECORD_AUDIO)) {
                micOn = false
                _state.update { it.copy(micEnabled = false, detail = "未授予麦克风权限 · 本次不带声音") }
                Log.w(TAG, "打开麦克风被拒绝：没有 RECORD_AUDIO 权限")
                return
            }
            micOn = on
            if (on && _state.value.streaming) {
                try {
                    ensureFactoryLocked()
                    ensureAudioTrackLocked()
                } catch (t: Throwable) {
                    Log.e(TAG, "创建音频轨道失败", t)
                }
            }
            runCatching { audioTrack?.setEnabled(on) }
            runCatching { pc?.setAudioRecording(on) }
            val pendingNextViewer = on && _state.value.streaming && pc != null && !audioAddedToPc
            _state.update {
                it.copy(
                    micEnabled = on,
                    detail = when {
                        pendingNextViewer -> "麦克风已开启，将在下一位观看端连接时生效"
                        else -> it.detail
                    },
                )
            }
            Log.i(TAG, "麦克风开关 -> $on（当前 PC 含音频轨：${audioAddedToPc}）")
        }
    }

    /** 前后摄像头切换（观看中才有效）。 */
    fun switchCamera() {
        synchronized(lock) {
            val cam = capturer
            if (!_state.value.streaming || cam == null) {
                _state.update { it.copy(detail = "请先开始直播再切换摄像头") }
                return
            }
            if (!captureRunning) {
                _state.update { it.copy(detail = "相机已暂停，回到前台后再切换") }
                return
            }
            try {
                cam.switchCamera(object : CameraVideoCapturer.CameraSwitchHandler {
                    override fun onCameraSwitchDone(isFrontFacing: Boolean) {
                        Log.i(TAG, "切换摄像头完成：front=$isFrontFacing")
                        _state.update {
                            it.copy(
                                frontCamera = isFrontFacing,
                                detail = "已切换到${if (isFrontFacing) "前置" else "后置"}摄像头",
                            )
                        }
                        previewRenderer?.let { renderer ->
                            runCatching { renderer.setMirror(isFrontFacing && _state.value.streaming) }
                        }
                    }

                    override fun onCameraSwitchError(errorDescription: String?) {
                        Log.e(TAG, "切换摄像头失败：$errorDescription")
                        _state.update { it.copy(detail = "切换摄像头失败：$errorDescription") }
                    }
                })
            } catch (t: Throwable) {
                Log.e(TAG, "switchCamera 抛出异常", t)
                _state.update { it.copy(detail = "切换摄像头失败：${t.message}") }
            }
        }
    }

    /** UI 把 SurfaceViewRenderer 挂到控制器上（页面打开 / 旋转后重建时都会调用）。 */
    fun attachPreview(renderer: SurfaceViewRenderer) {
        runOnMain {
            synchronized(lock) {
                val old = previewRenderer
                if (old != null && old !== renderer) {
                    previewSink?.let { sink -> runCatching { videoTrack?.removeSink(sink) } }
                    previewSink = null
                    previewSinkAttached = false
                }
                previewRenderer = renderer
                runCatching { renderer.setMirror(_state.value.frontCamera && _state.value.streaming) }
                attachPreviewSinkLocked()
                Log.d(TAG, "预览已绑定（videoTrack=${videoTrack != null} streaming=${_state.value.streaming}）")
            }
        }
    }

    fun detachPreview(renderer: SurfaceViewRenderer) {
        runOnMain {
            synchronized(lock) {
                previewSink?.let { sink ->
                    if (sink.renderer === renderer) {
                        runCatching { videoTrack?.removeSink(sink) }
                        previewSink = null
                        previewSinkAttached = false
                    }
                }
                runCatching { videoTrack?.removeSink(renderer) }
                if (previewRenderer === renderer) previewRenderer = null
                Log.d(TAG, "预览已解绑")
            }
        }
    }

    /** 切后台（ON_STOP）：系统会停相机，这里主动停止采集，PeerConnection 保持不动。 */
    fun onHostStop() {
        runOnMain {
            synchronized(lock) {
                if (!_state.value.streaming || !captureRunning) return@runOnMain
                try {
                    capturer?.stopCapture()
                    Log.i(TAG, "切后台：已暂停相机采集（PeerConnection 保持）")
                } catch (t: Throwable) {
                    Log.w(TAG, "暂停相机采集失败：${t.message}")
                }
                captureRunning = false
            }
        }
    }

    /** 回前台（ON_START）：恢复相机采集与预览。 */
    fun onHostStart() {
        runOnMain {
            synchronized(lock) {
                if (!_state.value.streaming || captureRunning) return@runOnMain
                if (capturer == null) return@runOnMain
                try {
                    startCaptureLocked()
                    Log.i(TAG, "回前台：已恢复相机采集")
                    attachPreviewSinkLocked()
                } catch (t: Throwable) {
                    Log.e(TAG, "恢复相机采集失败", t)
                    _state.update { it.copy(phase = LivePhase.Error, detail = "恢复相机失败：${t.message}") }
                }
            }
        }
    }

    /** App 退出（ViewModel onCleared）：释放 PeerConnectionFactory 与共享 EglBase。 */
    fun release() {
        runOnMain {
            synchronized(lock) {
                if (released) return@runOnMain
                released = true
                val viewer = currentViewerId
                if (viewer != null) {
                    sendBye(viewer, "shutdown")
                    Log.i(TAG, "App 退出：向观看端 $viewer 发送 bye(shutdown)")
                }
                currentViewerId = null
                runCatching { mqtt.removeTopicHandler(TOPIC_PREFIX) }
                if (_state.value.streaming) {
                    runCatching { mqtt.unsubscribe(WebrtcSignaling.cmdTopic(camId)) }
                }
                stopMediaLocked()
                factory = null
                WebrtcFactory.release()
                WebrtcEgl.release()
                _state.update { LiveUiState(camId = camId, detail = "已释放 WebRTC 资源") }
                Log.i(TAG, "WebrtcController 已释放")
            }
        }
    }

    /** 开播前的本地错误（没有权限、未连接 broker 等）：置为错误状态并显示在状态栏。 */
    fun reportError(message: String) {
        Log.w(TAG, "错误：$message")
        _state.update {
            it.copy(
                streaming = false,
                viewerId = null,
                phase = LivePhase.Error,
                detail = message,
                connectedAtMs = null,
            )
        }
    }

    // ------------------------------------------------------------------
    // 信令：入站
    // ------------------------------------------------------------------

    /** MqttManager 在 Netty 线程上回调（前缀 webrtc/）：解析后切到主线程处理。 */
    private fun onTopicMessage(topic: String, payload: ByteArray) {
        val expectTopic = WebrtcSignaling.cmdTopic(camId)
        if (topic != expectTopic) {
            Log.d(TAG, "忽略非当前 camId 的信令主题：$topic")
            return
        }
        val text = String(payload, StandardCharsets.UTF_8)
        val message = WebrtcSignaling.parse(text)
        if (message == null) {
            Log.w(TAG, "无法解析的信令（${payload.size}B）：${text.take(120)}")
            return
        }
        runOnMain {
            when (message) {
                is WebrtcSignaling.Offer -> handleOffer(message.from, message.sdp, message.iceServers)
                is WebrtcSignaling.Candidate -> {
                    if (message.to == null || message.to == camId) {
                        handleRemoteCandidate(message)
                    } else {
                        Log.d(TAG, "忽略发给 ${message.to} 的 candidate")
                    }
                }
                is WebrtcSignaling.Bye -> {
                    if (message.to == null || message.to == camId) {
                        handleBye(message.from, message.reason)
                    } else {
                        Log.d(TAG, "忽略发给 ${message.to} 的 bye")
                    }
                }
                else -> Log.d(TAG, "忽略信令：${message::class.simpleName}")
            }
        }
    }

    /**
     * 收到 offer：
     * 旧观看端先 bye(replaced) + 关旧 PC → 新建 PC → 加视频（麦克风开着时加音频）轨道
     * → setRemoteDescription(offer) → createAnswer → setLocalDescription → 发 answer
     * → 发 state=connecting → trickle candidate。
     */
    private fun handleOffer(viewerId: String, sdp: String, offerIceServers: List<IceServerEntry>? = null) {
        synchronized(lock) {
            if (!_state.value.streaming) {
                Log.w(TAG, "未开播，忽略来自 $viewerId 的 offer")
                return
            }
            val f = factory
            if (f == null) {
                Log.e(TAG, "factory 为空，无法处理 offer")
                return
            }
            if (viewerId.isEmpty()) {
                Log.w(TAG, "offer 缺少 from，忽略")
                return
            }

            // 单观看端：已有观看端（即使是同一个 viewerId 重发 offer）先收尾
            val oldViewer = currentViewerId
            val oldPc = pc
            if (oldPc != null) {
                if (oldViewer != null && oldViewer != viewerId) {
                    sendBye(oldViewer, "replaced")
                    Log.i(TAG, "观看端替换：向旧观看端 $oldViewer 发送 bye(replaced)")
                }
                closePeerConnectionLocked(oldPc)
            }
            currentViewerId = viewerId
            answerSent = false
            remoteDescriptionSet = false
            audioAddedToPc = false
            pendingLocalCandidates.clear()
            pendingRemoteCandidates.clear()

            // ICE 服务器选择（协议补充）：offer 带 iceServers 且 App 开关「使用观看端下发的 ICE 服务器」为开
            // → 本次会话用观看端下发的；否则用 App 里自己配的（旧「直播」Tab 两者都为空 → 只用 host candidate）。
            val appEntries = activeIceConfig.toEntries()
            val useViewer = activeIceConfig.useViewerProvided && !offerIceServers.isNullOrEmpty()
            val chosenEntries = if (useViewer) offerIceServers!! else appEntries
            val iceServers = IceServers.toWebrtcIceServers(chosenEntries)
            val iceSource = when {
                useViewer -> "观看端下发（${IceServers.summarize(chosenEntries)}）"
                activeIceConfig.useViewerProvided && offerIceServers == null ->
                    "App 配置（${IceServers.summarize(chosenEntries)}；offer 未带 iceServers）"
                else -> describeAppIceConfig(activeIceConfig)
            }
            Log.i(TAG, "本次会话 ICE 服务器来源：$iceSource，共 ${iceServers.size} 条")

            val config = PeerConnection.RTCConfiguration(iceServers).apply {
                sdpSemantics = PeerConnection.SdpSemantics.UNIFIED_PLAN
                continualGatheringPolicy = PeerConnection.ContinualGatheringPolicy.GATHER_CONTINUALLY
            }
            var created: PeerConnection? = null
            val observer = newPcObserver { created }
            val newPc = try {
                f.createPeerConnection(config, observer)
            } catch (t: Throwable) {
                Log.e(TAG, "创建 PeerConnection 失败", t)
                null
            }
            if (newPc == null) {
                currentViewerId = null
                _state.update {
                    it.copy(
                        phase = LivePhase.Error,
                        viewerId = null,
                        connectedAtMs = null,
                        detail = "创建 PeerConnection 失败",
                    )
                }
                return
            }
            created = newPc
            pc = newPc

            val vTrack = videoTrack
            if (vTrack != null) {
                configureSenderBitrate(newPc.addTrack(vTrack, listOf(STREAM_ID)))
            } else {
                Log.w(TAG, "videoTrack 为空，answer 里不会有视频")
            }
            if (micOn) {
                try {
                    ensureAudioTrackLocked()
                    audioTrack?.let {
                        it.setEnabled(true)
                        newPc.addTrack(it, listOf(STREAM_ID))
                        audioAddedToPc = true
                    }
                } catch (t: Throwable) {
                    Log.e(TAG, "添加音频轨道失败", t)
                }
            }

            val nowMs = System.currentTimeMillis()
            _state.update {
                it.copy(
                    phase = LivePhase.Connecting,
                    viewerId = viewerId,
                    connectedAtMs = null,
                    detail = "收到 offer（$viewerId），正在生成 answer…",
                    diagnostics = P2pDiagnostics(
                        iceSource = iceSource,
                        timeline = listOf(
                            IceTimelineEntry(
                                atMs = nowMs,
                                clock = IceCandidateParser.clock(nowMs),
                                event = "收到 offer",
                                detail = "viewer=$viewerId · $iceSource",
                            )
                        ),
                    ),
                )
            }
            Log.i(TAG, "收到 offer from=$viewerId（${sdp.length} chars），开始协商")
            startStatsPollingLocked(newPc)

            newPc.setRemoteDescription(
                object : MainSdpObserver(mainHandler) {
                    override fun handleSetSuccess() {
                        Log.i(TAG, "setRemoteDescription(offer) 成功，createAnswer")
                        synchronized(lock) {
                            if (pc !== newPc) return
                            remoteDescriptionSet = true
                            flushRemoteCandidatesLocked(newPc)
                        }
                        createAnswerLocked(newPc, viewerId)
                    }

                    override fun handleSetFailure(error: String?) {
                        failNegotiation(newPc, viewerId, "setRemoteDescription(offer) 失败：$error")
                    }
                },
                SessionDescription(SessionDescription.Type.OFFER, sdp),
            )
        }
    }

    private fun createAnswerLocked(pcRef: PeerConnection, viewerId: String) {
        pcRef.createAnswer(
            object : MainSdpObserver(mainHandler) {
                override fun handleCreateSuccess(description: SessionDescription?) {
                    if (description == null) {
                        failNegotiation(pcRef, viewerId, "createAnswer 成功但 description 为空")
                        return
                    }
                    Log.i(TAG, "createAnswer 成功（${description.description.length} chars），setLocalDescription")
                    pcRef.setLocalDescription(
                        object : MainSdpObserver(mainHandler) {
                            override fun handleSetSuccess() {
                                synchronized(lock) {
                                    if (pc !== pcRef) return
                                    val localSdp = pcRef.localDescription?.description
                                        ?: description.description
                                    answerSent = true
                                    sendAnswer(viewerId, localSdp)
                                    // 先发 answer，再补发协商期间攒下的本地 candidate
                                    flushLocalCandidatesLocked()
                                    publishState(viewerId, "connecting", null)
                                    Log.i(TAG, "已发送 answer 给 $viewerId（${localSdp.length} chars）+ state=connecting")
                                }
                            }

                            override fun handleSetFailure(error: String?) {
                                failNegotiation(pcRef, viewerId, "setLocalDescription(answer) 失败：$error")
                            }
                        },
                        description,
                    )
                }

                override fun handleCreateFailure(error: String?) {
                    failNegotiation(pcRef, viewerId, "createAnswer 失败：$error")
                }
            },
            MediaConstraints(),
        )
        Log.d(TAG, "已调用 createAnswer（pcRef=${pcRef.hashCode()}）")
    }

    private fun failNegotiation(pcRef: PeerConnection, viewerId: String, reason: String) {
        Log.e(TAG, "协商失败（viewer=$viewerId）：$reason")
        synchronized(lock) {
            if (pc !== pcRef) return
            publishState(viewerId, "error", reason)
            closePeerConnectionLocked(pcRef)
            currentViewerId = null
            _state.update {
                it.copy(
                    phase = if (it.streaming) LivePhase.Error else LivePhase.Idle,
                    viewerId = null,
                    connectedAtMs = null,
                    detail = reason,
                )
            }
        }
    }

    private fun handleRemoteCandidate(message: WebrtcSignaling.Candidate) {
        synchronized(lock) {
            val pcRef = pc
            if (pcRef == null) {
                Log.w(TAG, "收到 candidate 但当前没有 PeerConnection，忽略")
                return
            }
            if (message.candidate.isEmpty()) {
                Log.d(TAG, "收到表示收集结束的空 candidate，忽略")
                return
            }
            val candidate = IceCandidate(message.sdpMid, message.sdpMLineIndex, message.candidate)
            // 诊断面板：远端候选（按协议信令 candidate 串解析类型/地址/端口/raddr）
            IceCandidateParser.parse(message.candidate, message.sdpMid, direction = "remote")?.let {
                addRemoteCandidate(it)
            }
            if (!remoteDescriptionSet) {
                pendingRemoteCandidates.add(candidate)
                Log.d(TAG, "缓冲远端 candidate（remoteDescription 尚未设置完成）：${message.candidate.take(80)}")
                return
            }
            val ok = try {
                pcRef.addIceCandidate(candidate)
            } catch (t: Throwable) {
                Log.e(TAG, "addIceCandidate 抛出异常", t)
                false
            }
            if (ok) {
                Log.d(TAG, "已添加远端 candidate（mid=${message.sdpMid}, idx=${message.sdpMLineIndex}）：${message.candidate.take(80)}")
            } else {
                Log.w(TAG, "addIceCandidate 返回 false：${message.candidate.take(80)}")
            }
        }
    }

    private fun handleBye(from: String, reason: String?) {
        synchronized(lock) {
            val viewer = currentViewerId
            Log.i(TAG, "收到 bye from=$from reason=$reason（当前观看端=$viewer）")
            if (viewer != null && from != viewer) {
                Log.i(TAG, "bye 的 from=$from 不是当前观看端，忽略")
                return
            }
            val oldPc = pc
            pc = null
            currentViewerId = null
            answerSent = false
            remoteDescriptionSet = false
            if (oldPc != null) closePeerConnectionLocked(oldPc)
            if (_state.value.streaming) {
                _state.update {
                    it.copy(
                        phase = LivePhase.Waiting,
                        viewerId = null,
                        connectedAtMs = null,
                        detail = "观看端已挂断${if (reason != null) "（$reason）" else ""}，等待新的 offer…",
                    )
                }
            }
        }
    }

    // ------------------------------------------------------------------
    // PeerConnection 观察者（回调统一切到主线程）
    // ------------------------------------------------------------------

    private fun newPcObserver(owner: () -> PeerConnection?): PeerConnection.Observer =
        object : PeerConnection.Observer {
            /** 只处理当前 pc 的回调；旧 pc 的异步回调直接丢弃。 */
            private fun onMainIfCurrent(block: (PeerConnection) -> Unit) {
                runOnMain {
                    val self = owner() ?: return@runOnMain
                    if (self !== pc) return@runOnMain
                    block(self)
                }
            }

            override fun onSignalingChange(newState: PeerConnection.SignalingState?) {
                onMainIfCurrent { Log.d(TAG, "signalingState -> $newState") }
            }

            override fun onIceConnectionChange(newState: PeerConnection.IceConnectionState?) {
                onMainIfCurrent { self ->
                    Log.i(TAG, "iceConnectionState -> $newState")
                    appendTimeline("ICE $newState")
                    val viewer = currentViewerId
                    when (newState) {
                        PeerConnection.IceConnectionState.CONNECTED,
                        PeerConnection.IceConnectionState.COMPLETED,
                        -> {
                            iceDisconnectGeneration++
                            if (viewer != null) {
                                publishState(viewer, "connected", null)
                                _state.update {
                                    it.copy(
                                        phase = LivePhase.Connected,
                                        viewerId = viewer,
                                        connectedAtMs = System.currentTimeMillis(),
                                        detail = "ICE 已连接 · 正在向 $viewer 推流",
                                    )
                                }
                            }
                        }

                        PeerConnection.IceConnectionState.FAILED -> {
                            if (viewer != null) publishState(viewer, "error", "ICE 连接失败")
                            synchronized(lock) {
                                if (pc === self) pc = null
                                currentViewerId = null
                                closePeerConnectionLocked(self)
                                if (_state.value.streaming) {
                                    _state.update {
                                        it.copy(
                                            phase = LivePhase.Error,
                                            viewerId = null,
                                            connectedAtMs = null,
                                            detail = "ICE 连接失败（viewer=$viewer），等待新的 offer…",
                                        )
                                    }
                                }
                            }
                        }

                        PeerConnection.IceConnectionState.CLOSED -> {
                            Log.i(TAG, "ICE 已关闭（viewer=$viewer），释放 PC 并回到等待状态")
                            if (viewer != null) publishState(viewer, "closed", null)
                            synchronized(lock) {
                                if (pc === self) pc = null
                                currentViewerId = null
                                closePeerConnectionLocked(self)
                                if (_state.value.streaming) {
                                    _state.update {
                                        it.copy(
                                            phase = LivePhase.Waiting,
                                            viewerId = null,
                                            connectedAtMs = null,
                                            detail = "观看端连接已关闭，等待新的 offer…",
                                        )
                                    }
                                }
                            }
                        }

                        PeerConnection.IceConnectionState.DISCONNECTED -> {
                            Log.w(TAG, "ICE 暂时断开，${ICE_DISCONNECT_GRACE_MS}ms 内未恢复则关闭本次连接")
                            iceDisconnectGeneration++
                            val generation = iceDisconnectGeneration
                            mainHandler.postDelayed({
                                runOnMain {
                                    synchronized(lock) {
                                        if (pc !== self) return@runOnMain
                                        if (generation != iceDisconnectGeneration) return@runOnMain
                                        if (self.iceConnectionState() != PeerConnection.IceConnectionState.DISCONNECTED) return@runOnMain
                                        Log.w(TAG, "ICE 断开超时（viewer=$viewer），关闭 PC 并回到等待状态")
                                        if (viewer != null) publishState(viewer, "closed", "ICE 断开超时")
                                        pc = null
                                        currentViewerId = null
                                        closePeerConnectionLocked(self)
                                        if (_state.value.streaming) {
                                            _state.update {
                                                it.copy(
                                                    phase = LivePhase.Waiting,
                                                    viewerId = null,
                                                    connectedAtMs = null,
                                                    detail = "观看端已断开，等待新的 offer…",
                                                )
                                            }
                                        }
                                    }
                                }
                            }, ICE_DISCONNECT_GRACE_MS)
                        }

                        else -> {}
                    }
                }
            }

            override fun onIceConnectionReceivingChange(receiving: Boolean) {
                onMainIfCurrent { Log.d(TAG, "iceConnectionReceiving -> $receiving") }
            }

            override fun onIceGatheringChange(newState: PeerConnection.IceGatheringState?) {
                onMainIfCurrent {
                    Log.d(TAG, "iceGatheringState -> $newState")
                    appendTimeline("gathering $newState")
                }
            }

            override fun onIceCandidate(candidate: IceCandidate?) {
                val c = candidate ?: return
                if (c.sdp.isNullOrEmpty()) return
                onMainIfCurrent {
                    // 诊断面板：本地候选（从 IceCandidate.sdp 解析 typ=/raddr/rport）
                    IceCandidateParser.parse(c.sdp, c.sdpMid, direction = "local")?.let {
                        addLocalCandidate(it)
                    }
                    synchronized(lock) {
                        val viewer = currentViewerId ?: return@onMainIfCurrent
                        if (!answerSent) {
                            pendingLocalCandidates.add(c)
                            Log.d(TAG, "缓冲本地 candidate（answer 尚未发出）：${c.sdp.take(80)}")
                            return@onMainIfCurrent
                        }
                        sendCandidate(viewer, c)
                    }
                }
            }

            override fun onIceCandidateError(event: IceCandidateErrorEvent?) {
                onMainIfCurrent { Log.w(TAG, "onIceCandidateError: ${event?.errorText}") }
            }

            override fun onIceCandidatesRemoved(candidates: Array<out IceCandidate>?) {
                onMainIfCurrent { Log.d(TAG, "onIceCandidatesRemoved: ${candidates?.size ?: 0}") }
            }

            override fun onSelectedCandidatePairChanged(event: CandidatePairChangeEvent?) {
                onMainIfCurrent {
                    Log.i(TAG, "选中候选对：${event?.local} <-> ${event?.remote}")
                    appendTimeline(
                        "选中候选对变化",
                        "${describeCandidatePairEvent(event?.local)} ↔ ${describeCandidatePairEvent(event?.remote)}",
                    )
                }
            }

            override fun onAddStream(stream: MediaStream?) {
                Log.d(TAG, "onAddStream（Unified Plan 下不会用到）")
            }

            override fun onRemoveStream(stream: MediaStream?) {}

            override fun onDataChannel(channel: DataChannel?) {}

            override fun onRenegotiationNeeded() {
                Log.d(TAG, "onRenegotiationNeeded")
            }

            override fun onAddTrack(receiver: RtpReceiver?, streams: Array<out MediaStream>?) {
                Log.d(TAG, "onAddTrack（摄像头端不接收远端轨道）")
            }
        }

    // ------------------------------------------------------------------
    // 信令：出站（全部 QoS 1、retain=false）
    // ------------------------------------------------------------------

    private fun sendAnswer(viewerId: String, sdp: String) {
        publish(WebrtcSignaling.encodeAnswer(camId, viewerId, sdp), "answer(to=$viewerId)")
    }

    private fun sendCandidate(viewerId: String, candidate: IceCandidate) {
        publish(
            WebrtcSignaling.encodeCandidate(camId, viewerId, candidate.sdp, candidate.sdpMid, candidate.sdpMLineIndex),
            "candidate(to=$viewerId mid=${candidate.sdpMid} idx=${candidate.sdpMLineIndex})",
        )
    }

    private fun sendBye(viewerId: String, reason: String) {
        publish(WebrtcSignaling.encodeBye(camId, viewerId, reason), "bye(to=$viewerId reason=$reason)")
    }

    private fun publishState(viewerId: String, value: String, detail: String?) {
        publish(WebrtcSignaling.encodeState(camId, viewerId, value, detail), "state(to=$viewerId value=$value)")
    }

    private fun publish(json: String, what: String) {
        val topic = WebrtcSignaling.eventTopic(camId)
        mqtt.publishRaw(topic, json.toByteArray(StandardCharsets.UTF_8), SIGNAL_QOS, false) { error ->
            if (error != null) {
                Log.w(TAG, "信令发布失败 $what：${error.javaClass.simpleName}: ${error.message}")
            } else {
                Log.i(TAG, "已发布 $what -> $topic（${json.length} chars）")
            }
        }
    }

    private fun flushLocalCandidatesLocked() {
        val viewer = currentViewerId ?: return
        if (pendingLocalCandidates.isEmpty()) return
        for (c in pendingLocalCandidates) sendCandidate(viewer, c)
        Log.d(TAG, "补发 ${pendingLocalCandidates.size} 个本地 candidate")
        pendingLocalCandidates.clear()
    }

    private fun flushRemoteCandidatesLocked(pcRef: PeerConnection) {
        if (pendingRemoteCandidates.isEmpty()) return
        for (c in pendingRemoteCandidates) {
            val ok = try {
                pcRef.addIceCandidate(c)
            } catch (t: Throwable) {
                Log.e(TAG, "补加远端 candidate 失败", t)
                false
            }
            if (!ok) Log.w(TAG, "补加远端 candidate 返回 false：${c.sdp.take(80)}")
        }
        Log.d(TAG, "已补加 ${pendingRemoteCandidates.size} 个缓冲的远端 candidate")
        pendingRemoteCandidates.clear()
    }

    // ------------------------------------------------------------------
    // 媒体：工厂 / 采集 / 音轨 / PC 释放
    // ------------------------------------------------------------------

    private fun ensureFactoryLocked() {
        if (factory != null) return
        factory = WebrtcFactory.get(appContext)
    }

    private fun ensureVideoTrackLocked() {
        if (videoTrack != null) return
        val f = factory ?: throw IllegalStateException("PeerConnectionFactory 未初始化")
        val eglContext = WebrtcEgl.get().eglBaseContext
        val enumerator = Camera2Enumerator(appContext)
        val names = enumerator.deviceNames
        if (names.isEmpty()) throw IllegalStateException("没有可用摄像头（Camera2Enumerator 未枚举到设备）")
        val wantFront = _state.value.frontCamera
        val name = names.firstOrNull {
            if (wantFront) enumerator.isFrontFacing(it) else enumerator.isBackFacing(it)
        } ?: names.first()
        val isFront = enumerator.isFrontFacing(name)
        val eventsHandler = object : CameraVideoCapturer.CameraEventsHandler {
            override fun onCameraError(errorDescription: String?) {
                Log.e(TAG, "相机错误：$errorDescription")
                _state.update { it.copy(detail = "相机错误：$errorDescription") }
            }

            override fun onCameraDisconnected() {
                Log.e(TAG, "相机已断开")
            }

            override fun onCameraFreezed(errorDescription: String?) {
                Log.w(TAG, "相机画面冻结：$errorDescription")
            }

            override fun onCameraOpening(cameraId: String?) {
                Log.i(TAG, "正在打开相机：$cameraId")
            }

            override fun onFirstFrameAvailable() {
                Log.i(TAG, "相机首帧到达")
            }

            override fun onCameraClosed() {
                Log.i(TAG, "相机已关闭")
            }
        }
        val cam = enumerator.createCapturer(name, eventsHandler)
            ?: throw IllegalStateException("创建 CameraVideoCapturer 失败：$name")
        val source = f.createVideoSource(false)
        val helper = SurfaceTextureHelper.create(CAPTURE_THREAD_NAME, eglContext)
        cam.initialize(helper, appContext, source.capturerObserver)
        val track = f.createVideoTrack("video0", source)
        // 诊断用：统计视频轨道确实在出帧（只记前几帧，避免刷屏）
        val watch = FrameWatchSink()
        track.addSink(watch)
        frameWatchSink = watch
        capturer = cam
        surfaceTextureHelper = helper
        videoSource = source
        videoTrack = track
        _state.update { it.copy(frontCamera = isFront) }
        Log.i(TAG, "视频采集准备完成：camera=$name front=$isFront 目标 ${CAPTURE_WIDTH}x${CAPTURE_HEIGHT}@${CAPTURE_FPS}fps")
    }

    /** 给视频发送限个码率范围：避免暗场景下 libwebrtc 把分辨率一路降到 180p。 */
    private fun configureSenderBitrate(sender: RtpSender?) {
        if (sender == null) return
        try {
            val params = sender.parameters
            for (encoding in params.encodings) {
                encoding.minBitrateBps = MIN_VIDEO_BITRATE_BPS
                encoding.maxBitrateBps = MAX_VIDEO_BITRATE_BPS
                encoding.maxFramerate = CAPTURE_FPS
            }
            val ok = sender.setParameters(params)
            Log.i(
                TAG,
                "视频发送参数：min=$MIN_VIDEO_BITRATE_BPS max=$MAX_VIDEO_BITRATE_BPS maxFps=$CAPTURE_FPS setParameters=$ok",
            )
        } catch (t: Throwable) {
            Log.w(TAG, "设置视频码率参数失败：${t.message}")
        }
    }

    private fun ensureAudioTrackLocked() {
        if (audioTrack != null) return
        val f = factory ?: throw IllegalStateException("PeerConnectionFactory 未初始化")
        val source = f.createAudioSource(MediaConstraints())
        audioSource = source
        val track = f.createAudioTrack("audio0", source)
        track.setEnabled(micOn)
        audioTrack = track
        Log.i(TAG, "音频轨道已创建（enabled=$micOn）")
    }

    private fun attachPreviewSinkLocked() {
        val renderer = previewRenderer ?: return
        val track = videoTrack ?: return
        val existing = previewSink
        if (existing != null && existing.renderer === renderer && previewSinkAttached) return
        if (existing != null) {
            runCatching { track.removeSink(existing) }
            previewSink = null
            previewSinkAttached = false
        }
        val sink = PreviewSink(renderer)
        try {
            track.addSink(sink)
            previewSink = sink
            previewSinkAttached = true
            Log.d(TAG, "已把预览 SurfaceViewRenderer 挂到 videoTrack")
        } catch (t: Throwable) {
            Log.w(TAG, "addSink 失败：${t.message}")
        }
    }

    private fun startCaptureLocked() {
        val cam = capturer ?: return
        if (captureRunning) return
        cam.startCapture(CAPTURE_WIDTH, CAPTURE_HEIGHT, CAPTURE_FPS)
        captureRunning = true
        Log.i(TAG, "已开始采集 ${CAPTURE_WIDTH}x${CAPTURE_HEIGHT}@${CAPTURE_FPS}fps")
    }

    /** 关闭并释放一个 PC（先 close 再 dispose，避免回调继续打到旧 PC）。 */
    private fun closePeerConnectionLocked(target: PeerConnection) {
        if (pc === target) {
            pc = null
            stopStatsPollingLocked()
        }
        answerSent = false
        remoteDescriptionSet = false
        pendingLocalCandidates.clear()
        pendingRemoteCandidates.clear()
        try {
            target.close()
        } catch (t: Throwable) {
            Log.w(TAG, "PeerConnection.close 异常：${t.message}")
        }
        try {
            target.dispose()
        } catch (t: Throwable) {
            Log.w(TAG, "PeerConnection.dispose 异常：${t.message}")
        }
        audioAddedToPc = false
        Log.d(TAG, "旧 PeerConnection 已释放")
    }

    /** 关闭 PC、停止采集、释放轨道与相机（工厂与 EglBase 保留，下次开播可复用）。 */
    private fun stopMediaLocked() {
        stopStatsPollingLocked()
        val oldPc = pc
        pc = null
        if (oldPc != null) closePeerConnectionLocked(oldPc)
        answerSent = false
        remoteDescriptionSet = false
        pendingLocalCandidates.clear()
        pendingRemoteCandidates.clear()

        previewSink?.let { sink -> runCatching { videoTrack?.removeSink(sink) } }
        previewSink = null
        previewSinkAttached = false
        frameWatchSink?.let { sink -> runCatching { videoTrack?.removeSink(sink) } }
        frameWatchSink = null

        if (captureRunning) {
            try {
                capturer?.stopCapture()
            } catch (t: Throwable) {
                Log.w(TAG, "停止采集失败：${t.message}")
            }
            captureRunning = false
        }
        try {
            capturer?.dispose()
        } catch (t: Throwable) {
            Log.w(TAG, "释放采集器失败：${t.message}")
        }
        capturer = null
        try {
            surfaceTextureHelper?.dispose()
        } catch (t: Throwable) {
            Log.w(TAG, "释放 SurfaceTextureHelper 失败：${t.message}")
        }
        surfaceTextureHelper = null
        try {
            videoTrack?.dispose()
        } catch (t: Throwable) {
            Log.w(TAG, "释放视频轨道失败：${t.message}")
        }
        videoTrack = null
        try {
            videoSource?.dispose()
        } catch (t: Throwable) {
            Log.w(TAG, "释放视频源失败：${t.message}")
        }
        videoSource = null
        try {
            audioTrack?.dispose()
        } catch (t: Throwable) {
            Log.w(TAG, "释放音频轨道失败：${t.message}")
        }
        audioTrack = null
        try {
            audioSource?.dispose()
        } catch (t: Throwable) {
            Log.w(TAG, "释放音频源失败：${t.message}")
        }
        audioSource = null
        audioAddedToPc = false
    }

    // ------------------------------------------------------------------
    // 诊断面板：候选列表 / 时间线 / getStats（每 2 秒）
    // ------------------------------------------------------------------

    private fun describeAppIceConfig(config: IceConfig): String {
        val summary = IceServers.summarize(config.toEntries())
        return when {
            config.isEmpty && !config.useViewerProvided -> "未使用 ICE 服务器（仅 host）"
            config.isEmpty -> "App 未配 STUN/TURN（仅 host）· 开关：使用观看端下发"
            else -> "App 配置（$summary）" + if (config.useViewerProvided) " · 开关：使用观看端下发" else ""
        }
    }

    private fun appendTimeline(event: String, detail: String = "") {
        val nowMs = System.currentTimeMillis()
        _state.update { st ->
            val entry = IceTimelineEntry(atMs = nowMs, clock = IceCandidateParser.clock(nowMs), event = event, detail = detail)
            st.copy(
                diagnostics = st.diagnostics.copy(
                    timeline = (st.diagnostics.timeline + entry).takeLast(MAX_TIMELINE_ENTRIES),
                )
            )
        }
    }

    private fun addLocalCandidate(info: CandidateInfo) {
        var added = false
        _state.update { st ->
            val list = st.diagnostics.localCandidates
            if (list.any { it.raw == info.raw && it.mid == info.mid }) {
                st
            } else {
                added = true
                st.copy(diagnostics = st.diagnostics.copy(localCandidates = list + info))
            }
        }
        if (added) Log.i(TAG, "本地候选：${info.label}")
    }

    private fun addRemoteCandidate(info: CandidateInfo) {
        var added = false
        _state.update { st ->
            val list = st.diagnostics.remoteCandidates
            if (list.any { it.raw == info.raw && it.mid == info.mid }) {
                st
            } else {
                added = true
                st.copy(diagnostics = st.diagnostics.copy(remoteCandidates = list + info))
            }
        }
        if (added) Log.i(TAG, "远端候选：${info.label}")
    }

    private fun describeCandidatePairEvent(candidate: IceCandidate?): String {
        val text = candidate?.sdp ?: return "?"
        IceCandidateParser.parse(text)?.let { return it.label }
        return text.takeLast(60)
    }

    /** 每 2 秒调一次 pc.getStats()，把选中候选对/ RTT / 字节数刷进诊断面板。 */
    private fun startStatsPollingLocked(target: PeerConnection) {
        stopStatsPollingLocked()
        val token = statsPollToken
        val tick = object : Runnable {
            override fun run() {
                if (token != statsPollToken) return
                if (pc !== target) return
                try {
                    target.getStats(object : RTCStatsCollectorCallback {
                        override fun onStatsDelivered(report: RTCStatsReport?) {
                            if (report == null) return
                            runOnMain {
                                if (token != statsPollToken) return@runOnMain
                                if (pc !== target) return@runOnMain
                                applyStats(report)
                            }
                        }
                    })
                } catch (t: Throwable) {
                    Log.w(TAG, "getStats 调用失败：${t.message}")
                }
                mainHandler.postDelayed(this, STATS_POLL_INTERVAL_MS)
            }
        }
        mainHandler.postDelayed(tick, STATS_POLL_INTERVAL_MS)
    }

    private fun stopStatsPollingLocked() {
        statsPollToken++
    }

    private fun applyStats(report: RTCStatsReport) {
        val localCands = HashMap<String, RTCStats>()
        val remoteCands = HashMap<String, RTCStats>()
        var bestPair: RTCStats? = null
        var bestScore = -1.0
        val selectedPairIds = report.statsMap.values
            .filter { it.type == "transport" }
            .mapNotNull { it.members["selectedCandidatePairId"] as? String }
            .toSet()
        for (s in report.statsMap.values) {
            when (s.type) {
                "local-candidate" -> localCands[s.id] = s
                "remote-candidate" -> remoteCands[s.id] = s
                "candidate-pair" -> {
                    val m = s.members
                    val state = m["state"] as? String ?: ""
                    val nominated = m["nominated"] as? Boolean ?: false
                    val selected = m["selected"] as? Boolean ?: false
                    if (state == "succeeded" && (nominated || selected || s.id in selectedPairIds)) {
                        val sent = number(m["bytesSent"]) ?: 0.0
                        val recv = number(m["bytesReceived"]) ?: 0.0
                        val score = sent + recv + if (s.id in selectedPairIds || selected) 1e30 else 0.0
                        if (score >= bestScore) {
                            bestScore = score
                            bestPair = s
                        }
                    }
                }
            }
        }
        val nowMs = System.currentTimeMillis()
        val pair = bestPair
        if (pair == null) {
            _state.update {
                it.copy(diagnostics = it.diagnostics.copy(selectedPair = null, statsAtMs = nowMs))
            }
            return
        }
        val m = pair.members
        val localId = m["localCandidateId"] as? String
        val remoteId = m["remoteCandidateId"] as? String
        val localInfo = candidateFromStats(localId?.let { localCands[it] }, "local")
        val remoteStat = candidateFromStats(remoteId?.let { remoteCands[it] }, "remote")
        val remoteInfo = remoteStat
        val pairInfo = CandidatePairInfo(
            localType = localInfo?.type ?: "",
            remoteType = remoteInfo?.type ?: "",
            localText = localInfo?.label ?: (localId ?: "?"),
            remoteText = remoteInfo?.label ?: (remoteId ?: "?"),
            rttMs = number(m["currentRoundTripTime"])?.let { it * 1000.0 },
            bytesSent = number(m["bytesSent"])?.toLong() ?: 0L,
            bytesReceived = number(m["bytesReceived"])?.toLong() ?: 0L,
            state = m["state"] as? String ?: "",
            nominated = m["nominated"] as? Boolean ?: false,
            selected = m["selected"] as? Boolean ?: false,
        )
        _state.update {
            it.copy(
                diagnostics = it.diagnostics.copy(
                    selectedPair = pairInfo,
                    statsAtMs = nowMs,
                )
            )
        }
    }

    private fun candidateFromStats(s: RTCStats?, direction: String): CandidateInfo? {
        if (s == null) return null
        val m = s.members
        val type = (m["candidateType"] as? String)?.lowercase() ?: return null
        val address = (m["address"] as? String) ?: (m["ip"] as? String) ?: ""
        val port = number(m["port"])?.toInt() ?: 0
        val protocol = (m["protocol"] as? String)?.lowercase() ?: ""
        return CandidateInfo(
            type = type,
            address = address,
            port = port,
            protocol = protocol,
            raddr = m["relatedAddress"] as? String,
            rport = number(m["relatedPort"])?.toInt(),
            direction = direction,
            raw = "stats:${s.id}",
        )
    }

    private fun number(v: Any?): Double? = when (v) {
        is Number -> v.toDouble()
        else -> null
    }

    private fun hasPermission(permission: String): Boolean =
        ContextCompat.checkSelfPermission(appContext, permission) == PackageManager.PERMISSION_GRANTED

    private fun runOnMain(block: () -> Unit) {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            block()
        } else {
            mainHandler.post(block)
        }
    }

    /**
     * SdpObserver 适配器：libwebrtc 的回调在 signaling 线程上，
     * 这里统一切到主线程再处理，避免在 signaling 线程里重入 PeerConnection 调用。
     */
    private open class MainSdpObserver(private val main: Handler) : SdpObserver {
        final override fun onCreateSuccess(description: SessionDescription?) {
            main.post { handleCreateSuccess(description) }
        }

        final override fun onSetSuccess() {
            main.post { handleSetSuccess() }
        }

        final override fun onCreateFailure(error: String?) {
            main.post { handleCreateFailure(error) }
        }

        final override fun onSetFailure(error: String?) {
            main.post { handleSetFailure(error) }
        }

        open fun handleCreateSuccess(description: SessionDescription?) {
            Log.d(TAG, "onCreateSuccess: ${description?.type}")
        }

        open fun handleSetSuccess() {
            Log.d(TAG, "onSetSuccess")
        }

        open fun handleCreateFailure(error: String?) {
            Log.e(TAG, "onCreateFailure: $error")
        }

        open fun handleSetFailure(error: String?) {
            Log.e(TAG, "onSetFailure: $error")
        }
    }

    /** 把帧转发给 SurfaceViewRenderer，并记录渲染侧确实收到帧。 */
    private class PreviewSink(val renderer: SurfaceViewRenderer) : VideoSink {
        private val count = AtomicInteger(0)

        override fun onFrame(frame: VideoFrame) {
            val n = count.incrementAndGet()
            if (n <= 2 || n % 300 == 0) {
                Log.i(TAG, "预览 sink 收到帧 #$n：${frame.rotatedWidth}x${frame.rotatedHeight} rotation=${frame.rotation}")
            }
            renderer.onFrame(frame)
        }
    }

    /** 只用于诊断：确认视频轨道在出帧（不参与渲染）。 */
    private class FrameWatchSink : VideoSink {
        private val count = AtomicInteger(0)

        override fun onFrame(frame: VideoFrame) {
            val n = count.incrementAndGet()
            if (n <= 3 || n % 300 == 0) {
                Log.i(
                    TAG,
                    "视频轨道出帧 #$n：${frame.rotatedWidth}x${frame.rotatedHeight} rotation=${frame.rotation}",
                )
            }
        }
    }

    private companion object {
        const val TAG = "WebrtcController"
        const val TOPIC_PREFIX = "webrtc/"
        const val SIGNAL_QOS = 1
        const val STREAM_ID = "stream0"
        const val CAPTURE_THREAD_NAME = "WebrtcCaptureThread"
        const val CAPTURE_WIDTH = 1280
        const val CAPTURE_HEIGHT = 720
        const val CAPTURE_FPS = 30
        const val MIN_VIDEO_BITRATE_BPS = 300_000
        const val MAX_VIDEO_BITRATE_BPS = 2_500_000
        const val ICE_DISCONNECT_GRACE_MS = 5000L
        const val STATS_POLL_INTERVAL_MS = 2000L
        const val MAX_TIMELINE_ENTRIES = 40
    }
}
