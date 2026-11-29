# -*- coding: utf-8 -*-
"""r66 首页原型图（纯静态绘制，不参与 App 代码）。"""
from PIL import Image, ImageDraw, ImageFont, ImageFilter
import math

W, H = 1170, 2532
SCALE = 2  # 超采样

BG      = (28, 25, 23)
CARD    = (38, 34, 32)
CARD_HI = (48, 43, 40)
ACCENT  = (237, 120, 56)
ACCENT_SOFT = (60, 40, 30)
TEXT_HI = (250, 248, 245)
TEXT_MID= (176, 168, 160)
TEXT_LOW= (128, 120, 113)
HAIR    = (58, 52, 48)

F = "/System/Library/Fonts/Supplemental/"
def font(size, bold=False, cjk=False):
    if cjk:
        p = "/System/Library/Fonts/Supplemental/Hiragino Sans GB.ttc"
    else:
        p = F + ("Arial Bold.ttf" if bold else "Arial.ttf")
    try:
        return ImageFont.truetype(p, size * SCALE)
    except Exception:
        return ImageFont.load_default()

def rounded(draw, box, r, fill=None, outline=None, width=1):
    draw.rounded_rectangle([c*SCALE for c in box], radius=r*SCALE, fill=fill, outline=outline, width=width*SCALE)

def text(draw, xy, s, f, fill, anchor="la"):
    draw.text((xy[0]*SCALE, xy[1]*SCALE), s, font=f, fill=fill, anchor=anchor)

img = Image.new("RGB", (W*SCALE, H*SCALE), BG)
d = ImageDraw.Draw(img)

# ── 顶部小问候 ─────────────────────────────────────────────
text(d, (48, 120), "Good evening, Shovon", font(15), TEXT_LOW)

# ── 品牌行（logo + 名称 + slogan） ──────────────────────────
logo_box = (48, 168, 108, 228)
rounded(d, logo_box, 14, fill=(245, 240, 236))
# N 标：双色斜杠
d.line([(64*SCALE,218*SCALE),(82*SCALE,178*SCALE)], fill=(230,80,40), width=7*SCALE)
d.line([(82*SCALE,178*SCALE),(82*SCALE,218*SCALE)], fill=(120,90,200), width=7*SCALE)
d.line([(82*SCALE,218*SCALE),(100*SCALE,178*SCALE)], fill=(230,80,40), width=7*SCALE)
text(d, (124, 176), "NoteToOffer", font(24, bold=True), TEXT_HI)
text(d, (124, 210), "Your experience, translated into offers.", font(14), TEXT_MID)

# ── 行业动态 3 条 ──────────────────────────────────────────
y = 270
rounded(d, (48, y, W-48, y+208), 20, fill=CARD)
text(d, (72, y+18), "Industry radar", font(13, bold=True), TEXT_LOW)
text(d, (W-72, y+18), "3 new · today", font(12), TEXT_LOW, anchor="ra")
rows = [
    ("Meta",     "裁员 20%，同时缩小校招", "TechCrunch · 2h"),
    ("TikTok",   "休斯顿扩招 50%",        "Reuters · 5h"),
    ("SpaceX",   "Starship 业务扩招 3000 人", "Bloomberg · 8h"),
]
ry = y + 52
for comp, line, src in rows:
    d.ellipse([72*SCALE, (ry+7)*SCALE, (80*SCALE), (ry+15)*SCALE], fill=ACCENT)
    text(d, (94, ry), comp, font(15, bold=True), TEXT_HI)
    text(d, (94 + d.textlength(comp, font=font(15, bold=True))/SCALE + 12, ry), line, font(15, cjk=True), TEXT_HI)
    text(d, (W-72, ry+2), src, font(11), TEXT_LOW, anchor="ra")
    ry += 50

# ── 主卡：当前简历 ────────────────────────────────────────
y = 510
rounded(d, (48, y, W-48, y+430), 24, fill=CARD, outline=HAIR, width=1)
rounded(d, (76, y+34, 140, y+98), 16, fill=ACCENT_SOFT)
rounded(d, (92, y+52, 124, y+80), 6, outline=ACCENT, width=2); d.line([(98*SCALE,(y+60)*SCALE),(118*SCALE,(y+60)*SCALE)], fill=ACCENT, width=2*SCALE)
text(d, (160, y+36), "CURRENT RESUME", font(12, bold=True), ACCENT)
text(d, (160, y+66), "Backend / Microservices", font(24, bold=True), TEXT_HI)
text(d, (160, y+104), "Engineer", font(24, bold=True), TEXT_HI)
text(d, (160, y+150), "3 versions · Updated Nov 22 · 10 jobs matched", font(13), TEXT_MID)
# 主按钮
rounded(d, (76, y+196, W-76, y+268), 18, fill=ACCENT)
text(d, (W/2, y+232), "View current resume", font(19, bold=True), (255,255,255), anchor="mm")
# 次按钮：开始新一轮评审（用户要的主入口）
rounded(d, (76, y+286, W-76, y+356), 18, fill=(0,0,0), outline=HAIR, width=1)
text(d, (W/2, y+321), "Start a new review", font(19, bold=True), ACCENT, anchor="mm")

# ── 今天三件事（极简一行） ─────────────────────────────────
y = 970
rounded(d, (48, y, W-48, y+96), 20, fill=CARD)
text(d, (76, y+20), "Today", font(14, bold=True), TEXT_HI)
text(d, (76, y+50), "Log a brag  ·  Explore a direction  ·  Practice one question", font(13), TEXT_MID)
text(d, (W-76, y+32), "0/3", font(14, bold=True), TEXT_LOW, anchor="ra")

# ── 岗位列表（首屏可见 2 行） ──────────────────────────────
y = 1102
text(d, (48, y), "Roles matched to you", font(18, bold=True), TEXT_HI)
text(d, (W-48, y+4), "View all ›", font(13, bold=True), ACCENT, anchor="ra")
jobs = [
    ("Stripe",   "Backend Engineer · Singapore · Visa OK",        "2h"),
    ("Grab",     "Software Engineer, Payments · Remote",          "5h"),
    ("Shopee",   "Backend Engineer, Order · Singapore",           "1d"),
    ("Revolut",  "Java Engineer · Remote (EU) · Visa support",    "1d"),
]
jy = y + 44
for comp, role, t in jobs:
    rounded(d, (48, jy, W-48, jy+104), 18, fill=CARD, outline=HAIR, width=1)
    rounded(d, (72, jy+26, 124, jy+78), 14, fill=CARD_HI)
    text(d, (98, jy+52), comp[0], font(20, bold=True), TEXT_MID, anchor="mm")
    text(d, (140, jy+22), f"{comp} · {role}", font(15, bold=True), TEXT_HI)
    text(d, (140, jy+52), "Matched on Spring Boot, REST API, SQL", font(12), TEXT_MID)
    text(d, (W-72, jy+22), t, font(11), TEXT_LOW, anchor="ra")
    jy += 116

# ── 底部浮岛 tab bar ──────────────────────────────────────
bar = (36, H-118, W-36, H-34)
rounded(d, bar, 42, fill=(34,30,28), outline=HAIR, width=1)
labels = ["Home","Resume","Interview","Journal","Me"]

icons  = ["H","R","I","J","M"]
cx = (bar[0]+bar[2])/2
seg = (bar[2]-bar[0]) / 5
for i,(ic,lb) in enumerate(zip(icons,labels)):
    x = bar[0] + seg*(i+0.5)
    if i == 0:
        rounded(d, (x-70, bar[1]+12, x+70, bar[3]-10), 32, fill=ACCENT_SOFT)
    col = ACCENT if i==0 else TEXT_LOW
    text(d, (x, bar[1]+34), ic, font(18), col, anchor="mm")
    text(d, (x, bar[1]+58), lb, font(11, bold=(i==0)), col, anchor="mm")

# 底部渐隐提示（未显示完，可下滑）
for i in range(40):
    a = int(255 * (i/40))
    d.rectangle([0, (H-170+i)*SCALE, W*SCALE, (H-169+i)*SCALE], fill=(BG[0],BG[1],BG[2]))

img = img.resize((W, H), Image.LANCZOS)
img.save("r66-home-light-idea.png")
print("saved r66-home-light-idea.png")
