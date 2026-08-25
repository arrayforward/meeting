package browser

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"meeting/internal/config"
	"meeting/internal/mcp"
)

// Agent 视觉操作代理。
type Agent struct {
	mcp *mcp.Client
	vis *VisionClient
	cfg *config.Config
}

func NewAgent(mcpc *mcp.Client, vis *VisionClient, cfg *config.Config) *Agent {
	return &Agent{mcp: mcpc, vis: vis, cfg: cfg}
}

// JoinMeeting 导航到会议页并循环操作直到「已加入」，随后做机器校验。
func (a *Agent) JoinMeeting(ctx context.Context, pageURL string) error {
	if err := a.mcp.Navigate(ctx, pageURL); err != nil {
		return fmt.Errorf("navigate: %w", err)
	}
	if err := a.mcp.Wait(ctx, 1500); err != nil {
		return err
	}

	history := make([]string, 0, 8)
	minInterval := time.Duration(a.cfg.VisionMinIntervalMs) * time.Millisecond
	for step := 1; step <= a.cfg.VisionMaxSteps; step++ {
		roundStart := time.Now()
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		// 快速机器校验（零 LLM 成本）：自定义会议页若已「已加入」直接结束
		if joined, ok := a.machineJoined(ctx); ok && joined {
			break
		}

		png, err := a.captureScreenshot(ctx, pageURL)
		if err != nil {
			return fmt.Errorf("step %d screenshot: %w", step, err)
		}

		ctxText := a.buildContext(step, history)
		var act *Action
		var lastErr error
		// 最多 1 次重试（每次重试都消耗一次 LLM 调用，能省则省）
		for attempt := 0; attempt < 2; attempt++ {
			act, lastErr = a.vis.DecideAction(ctx, png, ctxText)
			if lastErr == nil {
				break
			}
			slog.Warn("vision call failed", "step", step, "attempt", attempt+1, "err", lastErr)
			_ = a.mcp.Wait(ctx, 2000)
		}
		if lastErr != nil {
			// 视觉调用持续失败：不中断入会流程，退化为等待后重试
			slog.Warn("vision degraded to wait", "step", step, "err", lastErr)
			act = &Action{Action: "wait", Ms: 2000, Reason: "vision api 暂时不可用，等待后重试"}
		}

		// 执行动作并记录结果
		result := a.execute(ctx, act)
		history = append(history, fmt.Sprintf("第%d轮: action=%s result=%s", step, act.Action, result))
		if len(history) > 5 {
			history = history[len(history)-5:]
		}

		if act.Action == "done" {
			// 串流页机器否决：连接已断开时的视觉 done 是误判（模型可能反复
			// 点击 #connectBtn 把连接来回切换），拒绝并继续循环。
			if connected, isTight, st := a.tightScreenStatus(ctx); isTight && !connected {
				slog.Warn("visual done rejected: stream not connected", "status", st)
				history = append(history, fmt.Sprintf("第%d轮: done 被拒绝（串流未连接: %s）", step, st))
				continue
			}
			break
		}

		// 控制截图频率（=视觉 LLM 调用频率）：不足最小间隔则补齐等待
		if elapsed := time.Since(roundStart); elapsed < minInterval {
			_ = a.mcp.Wait(ctx, int((minInterval-elapsed).Milliseconds()))
		}
	}

	// 串流页（TightScreen）机器保证上行旁路已安装且有帧流出：
	// 页面自带采集链路实测无效，必须靠注入的旁路脚本。
	// 断线判定容忍短暂重连（页面会自动 1s 重连），8s 内恢复则放行。
	connected := true
	for i := 0; i < 8; i++ {
		c, isTight, st := a.tightScreenStatus(ctx)
		if !isTight || c {
			break
		}
		connected = false
		slog.Warn("stream disconnected, waiting for reconnect", "status", st)
		_ = a.mcp.Wait(ctx, 1000)
	}
	if !connected {
		return fmt.Errorf("串流未连接且 8s 内未恢复，入会失败")
	}
	if err := a.ensureMicUplink(ctx); err != nil {
		return err
	}

	// 机器校验：仅自定义测试会议页（存在 #join-btn）强制校验「已加入」；
	// 通用页面（串流页等）以视觉 done 为准，状态仅作参考。
	st, err := a.PageState(ctx)
	if err != nil {
		return err
	}
	if st.HasJoinBtn && st.Status != "已加入" {
		return fmt.Errorf("join verification failed: status=%q", st.Status)
	}
	if st.HasJoinBtn {
		slog.Info("join verified", "status", st.Status)
	} else {
		slog.Info("join completed (visual done; 无机器校验点)", "status", st.Status)
	}
	return nil
}

// machineJoined 用 evaluate 零成本检查自定义会议页是否已「已加入」。
// 返回 (是否已加入, 检查是否成功执行)；仅 evaluate 报错时 ok=false。
// 页面无 #status 时 JS 返回 null，joined=false、ok=true（不中断循环）。
func (a *Agent) machineJoined(ctx context.Context) (bool, bool) {
	out, err := a.mcp.Evaluate(ctx,
		"(()=>{const el=document.querySelector('#status');return el?el.textContent:null})()")
	if err != nil {
		return false, false
	}
	return strings.TrimSpace(out) == "已加入", true
}

// captureScreenshot 截图，带重试；连续失败视为渲染进程异常，自动重新加载页面恢复。
func (a *Agent) captureScreenshot(ctx context.Context, pageURL string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		png, err := a.mcp.Screenshot(ctx)
		if err == nil {
			return png, nil
		}
		lastErr = err
		slog.Warn("screenshot failed, retrying", "attempt", attempt+1, "err", err)
		_ = a.mcp.Wait(ctx, 1500)
	}
	slog.Warn("screenshot persistently failed; reloading page", "url", pageURL)
	if err := a.mcp.Navigate(ctx, pageURL); err != nil {
		return "", lastErr
	}
	_ = a.mcp.Wait(ctx, 2500)
	return a.mcp.Screenshot(ctx)
}

// buildContext 组装送视觉模型的文本上下文。
func (a *Agent) buildContext(step int, history []string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("当前为第 %d 次观察。最近动作历史：\n", step))
	for _, h := range history {
		b.WriteString("- " + h + "\n")
	}
	if len(history) == 0 {
		b.WriteString("- （尚无动作）\n")
	}
	return b.String()
}

// execute 执行动作，返回结果描述（成功/失败原因），不返回错误以保持循环继续。
func (a *Agent) execute(ctx context.Context, act *Action) string {
	var err error
	switch act.Action {
	case "click":
		err = a.mcp.Click(ctx, act.Selector)
	case "type":
		err = a.mcp.TypeText(ctx, act.Selector, act.Text)
	case "evaluate":
		_, err = a.mcp.Evaluate(ctx, act.Script)
	case "tap":
		err = a.tap(ctx, act)
	case "wait":
		ms := act.Ms
		if ms <= 0 {
			ms = 1000
		}
		err = a.mcp.Wait(ctx, ms)
	case "done":
		return "ok"
	default:
		return fmt.Sprintf("unknown action %q, ignored", act.Action)
	}
	if err != nil {
		return "error: " + err.Error()
	}
	slog.Info("action ok", "action", act.Action, "selector", act.Selector, "reason", act.Reason)
	return "ok"
}

// tightScreenStatus 读取串流页连接状态。isTight=false 表示非串流页（无 #connectBtn）。
func (a *Agent) tightScreenStatus(ctx context.Context) (connected, isTight bool, status string) {
	out, err := a.mcp.Evaluate(ctx,
		`(()=>{const c=document.querySelector('#connectBtn');if(!c)return 'not-tight';const s=document.querySelector('#status');return 'tight|'+(s?s.textContent:'')})()`)
	if err != nil || out == "not-tight" {
		return true, false, ""
	}
	status = strings.TrimSpace(strings.TrimPrefix(out, "tight|"))
	return strings.Contains(status, "已连接"), true, status
}

// ensureMicUplink 在串流页（TightScreen）上安装上行语音旁路。
// 页面自带采集（#btnMic 启动的 AudioWorklet 链路）实测一帧都发不出；
// 且 App 端 AudioTrack 固定 48kHz 不重采样（16k 数据会 3 倍速快放），
// 因此在页面内自建 getUserMedia 采集 + 独立 WebSocket，按 App 协议
// （[0x00, ...48kHz s16le PCM]）直接向手机发送 mic 帧。
func (a *Agent) ensureMicUplink(ctx context.Context) error {
	out, err := a.mcp.Evaluate(ctx, `(()=>{return document.querySelector('#btnMic')?'yes':'no'})()`)
	if err != nil {
		return fmt.Errorf("check tightscreen page: %w", err)
	}
	if out != "yes" {
		return nil // 非串流页，无需处理
	}
	res, err := a.mcp.Evaluate(ctx, uplinkBypassJS)
	if err != nil {
		return fmt.Errorf("install uplink bypass: %w", err)
	}
	if res != "installed" && res != "already-running" {
		return fmt.Errorf("install uplink bypass: %s", res)
	}
	// 验证帧确实在发出：计数应递增（采集持续推流，含静音帧）。
	// AudioContext 可能处于 suspended（新页面无真实手势时），先显式 resume 再验。
	for attempt := 0; attempt < 3; attempt++ {
		_, _ = a.mcp.Evaluate(ctx, `(async()=>{if(window.__upCap&&window.__upCap.ctx.state!=='running'){try{await window.__upCap.ctx.resume()}catch(e){}}return window.__upCap?window.__upCap.ctx.state:'none'})()`)
		s1, err := a.mcp.Evaluate(ctx, `String(window.__upSent||0)`)
		if err != nil {
			return fmt.Errorf("uplink bypass stat: %w", err)
		}
		_ = a.mcp.Wait(ctx, 1200)
		s2, err := a.mcp.Evaluate(ctx, `String(window.__upSent||0)`)
		if err != nil {
			return fmt.Errorf("uplink bypass stat: %w", err)
		}
		if s1 != s2 {
			slog.Info("mic uplink bypass installed", "frames_sent", s2)
			return nil
		}
		slog.Warn("uplink bypass no frames, retrying", "attempt", attempt+1, "sent", s2)
	}
	return fmt.Errorf("上行旁路无音频帧发出（__upSent 不增长）")
}

// uplinkBypassJS 是注入串流页的上行旁路脚本（幂等）。
const uplinkBypassJS = `(async()=>{
  if (window.__upCap) return 'already-running';
  if (!window.__upWs || window.__upWs.readyState !== 1) {
    const nws = new WebSocket(location.origin.replace(/^http/, 'ws') + '/');
    nws.binaryType = 'arraybuffer';
    nws.onmessage = ()=>{};
    window.__upWs = nws;
    await new Promise(r=>{ nws.onopen=()=>r(1); nws.onerror=()=>r(0); setTimeout(()=>r(0), 4000); });
    if (nws.readyState !== 1) return 'ws-open-failed';
  }
  const ws = window.__upWs;
  const stream = await navigator.mediaDevices.getUserMedia({audio:{
    channelCount:1, echoCancellation:false, noiseSuppression:false, autoGainControl:false}});
  const actx = new AudioContext();
  const src = actx.createMediaStreamSource(stream);
  const sp = actx.createScriptProcessor(2048, 1, 1);
  const gain = actx.createGain(); gain.gain.value = 0;
  const target = 48000, frameLen = 1920;   // 40ms @48k，匹配 App 端 AudioTrack
  let out = new Int16Array(0);
  window.__upSent = 0;
  sp.onaudioprocess = (e)=>{
    const ch = e.inputBuffer.getChannelData(0);
    const step = actx.sampleRate / target;
    const n = Math.floor(ch.length / step);
    const pcm = new Int16Array(n);
    for (let i=0;i<n;i++){
      let v = ch[Math.floor(i*step)];
      v = v<-1?-1 : v>1?1 : v;
      pcm[i] = (v*0x7fff)|0;
    }
    const merged = new Int16Array(out.length + pcm.length);
    merged.set(out); merged.set(pcm, out.length); out = merged;
    while (out.length >= frameLen) {
      const frame = out.slice(0, frameLen); out = out.slice(frameLen);
      if (ws.readyState === 1) {
        const buf = new Uint8Array(1 + frame.byteLength);
        buf[0] = 0;
        buf.set(new Uint8Array(frame.buffer), 1);
        ws.send(buf);
        window.__upSent++;
      }
    }
  };
  src.connect(sp); sp.connect(gain); gain.connect(actx.destination);
  if (actx.state !== 'running') { try { await actx.resume(); } catch(e){} }
  window.__upCap = {stream, ctx: actx, sp};
  return 'installed';
})()`

// tap 在手机串流画布上按相对坐标（0~1）合成一次触摸点按。
func (a *Agent) tap(ctx context.Context, act *Action) error {
	if act.X == nil || act.Y == nil {
		return fmt.Errorf("tap 需要 x/y（0~1 相对坐标）")
	}
	x, y := *act.X, *act.Y
	if x < 0 || x > 1 || y < 0 || y > 1 {
		return fmt.Errorf("tap 坐标越界 x=%.3f y=%.3f", x, y)
	}
	out, err := a.mcp.Evaluate(ctx, tapScript(x, y))
	if err != nil {
		return err
	}
	if out == "no canvas" {
		return fmt.Errorf("页面上没有画布，无法 tap")
	}
	return nil
}

// tapScript 生成在串流画布（canvas#screen）上合成触摸点按的 JS。
// 画布的 pointerdown 监听会调用 setPointerCapture；合成事件的 pointerId 不是
// 活动指针，调用会抛 NotFoundError 并中断监听导致点按丢失，因此先打桩该方法。
func tapScript(x, y float64) string {
	return fmt.Sprintf(`(()=>{
  const c = document.querySelector('canvas#screen') || document.querySelector('canvas');
  if (!c) return 'no canvas';
  try { c.setPointerCapture = function(){}; c.releasePointerCapture = function(){}; } catch(e){}
  const r = c.getBoundingClientRect();
  const cx = r.left + %f*r.width, cy = r.top + %f*r.height;
  const base = {bubbles:true, cancelable:true, composed:true, pointerId:1, pointerType:'touch', isPrimary:true, clientX:cx, clientY:cy};
  c.dispatchEvent(new PointerEvent('pointerdown', Object.assign({}, base, {button:0, buttons:1})));
  c.dispatchEvent(new PointerEvent('pointerup', Object.assign({}, base, {button:0, buttons:0})));
  return 'tap@'+Math.round(cx)+','+Math.round(cy);
})()`, x, y)
}

// PageState 读取页面关键状态（供语音闭环与最终校验）。
type PageState struct {
	Status     string // #status 文本
	MicLevel   string // #mic-level 宽度百分比
	LogTail    string // #log 末尾 500 字符
	HasJoinBtn bool   // 页面是否含 #join-btn（自定义测试页特征）
	Joined     bool
}

func (a *Agent) PageState(ctx context.Context) (*PageState, error) {
	script := `JSON.stringify({
		status: (document.querySelector('#status')||{textContent:''}).textContent,
		mic: (document.querySelector('#mic-level')||{style:{}}).style.width,
		log: (document.querySelector('#log')||{textContent:''}).textContent.slice(-500),
		hasJoinBtn: !!document.querySelector('#join-btn')
	})`
	out, err := a.mcp.Evaluate(ctx, script)
	if err != nil {
		return nil, err
	}
	st := &PageState{}
	if err := parseStateJSON(out, st); err != nil {
		return nil, err
	}
	st.Joined = st.Status == "已加入"
	return st, nil
}
