#!/usr/bin/env python3
# qa_v441_local.py — v4.4.1（线上修复小刀）断言族：D0-1 心跳透传 / D0-2 生命周期三件套 / D0-3 文案与更名。
# 运行：cd server && python3 scripts/qa_v441_local.py（纯静态，无需起服务器；服务端行为由 Go 单测覆盖）
# 口径：MASTER-42 05 任务书 D0 验收条款逐条对照。
import os, re, sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))          # server/
IOS = os.path.join(os.path.dirname(ROOT), "ios", "PivotPath")               # ios/PivotPath

PASS, FAIL = 0, 0
def check(name, ok, note=""):
    global PASS, FAIL
    if ok:
        PASS += 1
        print(f"  ✓ {name}")
    else:
        FAIL += 1
        print(f"  ✗ {name}  {note}")

def swift_src(rel):
    with open(os.path.join(IOS, rel), encoding="utf-8") as f:
        return f.read()

def all_swift():
    blob = []
    for r, _, fs in os.walk(IOS):
        for f in fs:
            if f.endswith(".swift"):
                with open(os.path.join(r, f), encoding="utf-8") as fh:
                    blob.append(fh.read())
    return "\n".join(blob)

print("== D0-1 Bug1：Seq:0 防冻心跳透传 ==")
lv = swift_src("Features/Resume/RoundtableLiveView.swift")
check("D0-1a 心跳透传分支在场（if ev.seq == 0 → append + continue）",
      bool(re.search(r'if ev\.seq == 0 \{\s*events\.append\(ev\)\s*continue\s*\}', lv)), "")
check("D0-1b 透传分支位于 cursor guard 之前（旧丢弃点 :432 前插）",
      lv.find("if ev.seq == 0") < lv.find("guard ev.seq > cursor"), "")
check("D0-1c 心跳分支零埋点（rt_seat_speaking 仅在 seq>0 路径）",
      lv.find("if ev.seq == 0") < lv.find('app.analyticsTrack("rt_seat_speaking"') and
      not re.search(r'if ev\.seq == 0[^}]*analyticsTrack', lv), "")
check("D0-1d 加固2 注释在场（禁止直接 ForEach(events)——id=0 复用防线）",
      "禁止任何直接 ForEach(events)" in lv or "禁止直接 ForEach(events)" in lv, "")
check("D0-1e 客户端消费口齐全（heartbeatText 过滤消费——文案轮转渲染位）",
      "heartbeatText" in lv and 'events.last(where: { $0.isSeat && $0.state == "speaking"' in lv, "")

print("== D0-2 Bug2：生命周期三件套 ==")
al = swift_src("InterviewKit/AudioLifecycle.swift")
tts = swift_src("InterviewKit/TTSTriplePlayer.swift")
vad = swift_src("InterviewKit/VADKit.swift")
qv = swift_src("InterviewKit/QuestionVoice.swift")
app = swift_src("PivotPathApp.swift")
room = swift_src("Features/Interview/InterviewRoomView.swift")
check("D0-2a AudioLifecycle 协调器文件在场（三事件 suspend/resume/mediaReset）",
      "case suspend" in al and "case resume" in al and "case mediaReset" in al, "")
check("D0-2b ② interruption 通知观察（.began → 挂起；.ended+.shouldResume → 恢复）",
      "interruptionNotification" in al and ".began" in al and "shouldResume" in al, "")
check("D0-2c ③ mediaServicesWereReset 观察在场",
      "mediaServicesWereResetNotification" in al, "")
check("D0-2d ① App 级 scenePhase 桥接（RootTabView onChange → 协调器）",
      "scenePhase" in app and "AudioLifecycle.shared.scenePhase" in app, "")
check("D0-2e TTS 播放器挂起/恢复 API（保位置续播，非 stop 语义）",
      "func pauseForInterruption" in tts and "func resumeFromInterruption" in tts, "")
check("D0-2f VADKit.ensureMic 自愈（engine 死亡 → 先洗后重建 tap）",
      "func ensureMic" in vad and "engine.isRunning" in vad, "")
check("D0-2g QuestionVoice 合成器挂起/续播",
      "func pauseForInterruption" in qv and "continueSpeaking" in qv, "")
check("D0-2h 面试舱接线（register + handleAudioLifecycle + unregister）",
      'AudioLifecycle.shared.register("interview_room")' in room and
      "handleAudioLifecycle" in room and 'unregister("interview_room")' in room, "")
check("D0-2i 相位分型恢复（aiSpeaking→TTS 续播；waiting/speaking/reviveListening→ASR 重启）",
      "case .aiSpeaking" in room and "speech.startSegments()" in room, "")
check("D0-2j mediaReset 兜底（TTS 按播完收口 onDone——状态机不冻结）",
      "mediaReset" in room and "ttsPlayer.onDone?()" in room, "")

print("== D0-3 文案与清理小刀 ==")
itv = swift_src("Features/Interview/InterviewTabView.swift")
me = swift_src("Features/Me/MeView.swift")
# v5.0 FR-50-01/02 值适配：PathsView/InterviewHomeView 退役——零泄漏抽查改 CoverageTabView（随手记 Tab）
paths = swift_src("Features/Capture/CaptureTabView.swift")
models = swift_src("Core/Models.swift")
ih = swift_src("Features/Interview/InterviewHomeV5View.swift")
check("D0-3a InterviewTabView 两处泄漏清零（先完成/开始第一场圆桌评审）",
      "先完成第一场圆桌评审" in itv and "开始第一场圆桌评审" in itv and "先完成第一次深挖" not in itv, "")
check("D0-3b MeView footer 工程叙事退役（你说，我们记；v4.5 命名定版后品牌字升级为「简历随手记 · 你说，我们记」）",
      "你说，我们记" in me and "单一用户" not in me, "")
check("D0-3c Tab 枚举 v5.0 定稿（FR-50-01：start/resume/interview/capture/me；.growth/.paths/.tools 清零）",
      "case start, resume, interview, capture, me" in app and "= .start" in app and ".growth" not in app and ".paths" not in app and ".tools" not in app, "")
check("D0-3d Tab 显示名 v5.0 定稿（首页/简历/面试/随手记/我的）",
      all(f'Label("{n}"' in app for n in ["首页", "简历", "面试", "随手记", "我的"]), "")
# 深挖零泄漏：全 Swift 用户面（字符串字面量内）——注释豁免
userface_leaks = []
for src_name, src in [("PathsView", paths), ("InterviewTabView", itv), ("Models", models), ("InterviewHomeView", ih), ("App", app)]:
    for m in re.finditer(r'"[^"\n]*深挖[^"\n]*"', src):
        userface_leaks.append(f"{src_name}: {m.group(0)[:40]}")
check("D0-3e 用户面「深挖」零泄漏（抽查 5 文件字符串字面量）", not userface_leaks,
      "; ".join(userface_leaks[:3]))
check("D0-3f 灰按钮/占位零新增（敬请期待/即将上线/暂未开放——灰度 404 态文案除外）",
      "敬请期待" not in all_swift() and "即将上线" not in all_swift(), "")

print("== 体检闸门 ==")
import subprocess
r1 = subprocess.run([sys.executable, os.path.join(os.path.dirname(ROOT), "onekey", "scripts", "swift_typecheck.py"), IOS],
                    capture_output=True, text=True)
check("G-类型 swift_typecheck 四族全绿", r1.returncode == 0, r1.stdout.strip().split("\n")[-1] if r1.returncode else "")
r2 = subprocess.run([sys.executable, os.path.join(os.path.dirname(ROOT), "onekey", "scripts", "swift_lint.py")],
                    capture_output=True, text=True, cwd=os.path.join(os.path.dirname(ROOT), "onekey"))
check("G-lint swift_lint 41 Swift + 27 shell 全绿", "全部通过" in r2.stdout, "")

print(f"\n===== qa_v441: {PASS} PASS / {FAIL} FAIL =====")
sys.exit(1 if FAIL else 0)
