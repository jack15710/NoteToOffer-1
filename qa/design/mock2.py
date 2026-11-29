# -*- coding: utf-8 -*-
"""r66 首页原型图 v2（静态绘制，两种配色）。"""
from PIL import Image, ImageDraw, ImageFont

W, H, S = 1170, 2532, 2
F = "/System/Library/Fonts/Supplemental/"
CJK = F + "Hiragino Sans GB.ttc"
LAT = F + "Arial.ttf"
LATB = F + "Arial Bold.ttf"

def font(size, bold=False, cjk=False):
    p = CJK if cjk else (LATB if bold else LAT)
    return ImageFont.truetype(p, size*S)

def build(dark=True, out="r66-home-mock.png"):
    if dark:
        BG, CARD, CARD_HI, HAIR = (28,25,23), (38,34,32), (50,45,42), (58,52,48)
        TXT, MID, LOW = (250,248,245), (176,168,160), (128,120,113)
    else:
        BG, CARD, CARD_HI, HAIR = (250,248,245), (255,255,255), (245,240,235), (228,220,212)
        TXT, MID, LOW = (28,25,23), (110,102,96), (150,142,136)
    ACC = (237,120,56); ACC_SOFT = (60,40,30) if dark else (255,236,226)

    img = Image.new("RGB", (W*S, H*S), BG); d = ImageDraw.Draw(img)
    def rr(box, r, fill=None, outline=None, w=1):
        d.rounded_rectangle([c*S for c in box], radius=r*S, fill=fill, outline=outline, width=w*S)
    def tx(xy, s, f, fill, anchor="la"):
        d.text((xy[0]*S, xy[1]*S), s, font=f, fill=fill, anchor=anchor)

    # 小问候
    tx((56, 150), "Good evening, Shovon", font(14), LOW)
    # 品牌
    rr((56, 196, 116, 256), 14, fill=(255,255,255) if not dark else (245,240,236))
    d.line([(72*S,246*S),(90*S,206*S)], fill=(230,80,40), width=7*S)
    d.line([(90*S,206*S),(90*S,246*S)], fill=(120,90,200), width=7*S)
    d.line([(90*S,246*S),(108*S,206*S)], fill=(230,80,40), width=7*S)
    tx((132, 204), "NoteToOffer", font(24, True), TXT)
    tx((132, 238), "Your experience, translated into offers.", font(13), MID)

    # 行业动态 3 条
    y = 300; h = 214
    rr((44, y, W-44, y+h), 22, fill=CARD)
    tx((72, y+18), "INDUSTRY RADAR", font(11, True), LOW)
    tx((W-72, y+18), "3 new today", font(11), LOW, "ra")
    rows = [("Meta","裁员 20%，同时缩小校招","TechCrunch · 2h"),
            ("TikTok","休斯顿扩招 50%","Reuters · 5h"),
            ("SpaceX","Starship 业务扩招 3000 人","Bloomberg · 8h")]
    ry = y+50
    for comp, line, src in rows:
        d.ellipse([72*S, (ry+8)*S, 82*S, (ry+18)*S], fill=ACC)
        tx((96, ry), comp, font(15, True), TXT)
        wcomp = d.textlength(comp, font=font(15, True))/S
        tx((96+wcomp+14, ry), line, font(15, cjk=True), TXT)
        tx((W-72, ry+2), src, font(10), LOW, "ra")
        ry += 52

    # 主卡
    y = 556; h = 424
    rr((44, y, W-44, y+h), 26, fill=CARD, outline=HAIR)
    rr((72, y+34, 136, y+98), 16, fill=ACC_SOFT)
    rr((92, y+52, 116, y+80), 6, outline=ACC, w=2)
    d.line([(97*S,(y+60)*S),(111*S,(y+60)*S)], fill=ACC, width=2*S)
    tx((156, y+34), "CURRENT RESUME", font(11, True), ACC)
    tx((156, y+62), "Backend / Microservices Engineer", font(21, True), TXT)
    tx((156, y+108), "3 versions · Updated Nov 22 · 10 jobs matched", font(12), MID)
    rr((72, y+168, W-72, y+240), 18, fill=ACC)
    tx((W/2, y+204), "View current resume", font(18, True), (255,255,255), "mm")
    rr((72, y+256, W-72, y+328), 18, fill=None, outline=ACC if not dark else (120,80,60), w=1)
    tx((W/2, y+292), "Start a new review", font(18, True), ACC, "mm")

    # 今天（一行）
    y = 1016; h = 92
    rr((44, y, W-44, y+h), 20, fill=CARD)
    tx((72, y+16), "Today", font(14, True), TXT)
    tx((72, y+46), "Log a brag  ·  Explore a direction  ·  Practice one question", font(12), MID)
    tx((W-72, y+30), "0/3", font(14, True), LOW, "ra")

    # 两个紧凑入口
    y = 1136; h = 132; wcard = (W-44*2-24)/2
    for i,(title, sub) in enumerate([("Resume variants","2 this month"), ("Direction discovery","1 this month")]):
        x = 44 + i*(wcard+24)
        rr((x, y, x+wcard, y+h), 20, fill=CARD, outline=HAIR)
        rr((x+24, y+22, x+64, y+62), 12, fill=ACC_SOFT if i==0 else ((48,44,70) if dark else (240,236,255)))
        tx((x+28, y+76), title, font(14, True), TXT)
        tx((x+28, y+102), sub, font(11), MID)

    # 岗位列表
    y = 1300
    tx((44, y), "Roles matched to you", font(17, True), TXT)
    tx((W-44, y+4), "View all ›", font(12, True), ACC, "ra")
    jobs = [("Stripe","Backend Engineer · Singapore · Visa OK","2h"),
            ("Grab","Software Engineer, Payments · Remote","5h"),
            ("Shopee","Backend Engineer, Order · Singapore","1d")]
    jy = y+44
    for comp, role, t in jobs:
        rr((44, jy, W-44, jy+104), 18, fill=CARD, outline=HAIR)
        rr((68, jy+26, 120, jy+78), 14, fill=CARD_HI)
        tx((94, jy+52), comp[0], font(18, True), MID, "mm")
        tx((136, jy+20), f"{comp} · {role}", font(14, True), TXT)
        tx((136, jy+50), "Matched on Spring Boot, REST API, SQL", font(11), MID)
        tx((W-68, jy+20), t, font(10), LOW, "ra")
        jy += 112
    # 渐隐 + 更多提示
    tx((W/2, jy+14), "Scroll for 7 more jobs", font(11), LOW, "mm")

    # 底部浮岛
    bar = (36, H-118, W-36, H-34)
    rr(bar, 42, fill=(34,30,28) if dark else (255,255,255), outline=HAIR)
    labels = ["Home","Resume","Interview","Journal","Me"]
    seg = (bar[2]-bar[0])/5
    for i,lb in enumerate(labels):
        cx = bar[0]+seg*(i+.5)
        if i == 0: rr((cx-70, bar[1]+12, cx+70, bar[3]-10), 32, fill=ACC_SOFT)
        col = ACC if i==0 else LOW
        tx((cx, bar[1]+30), lb[0], font(16, True), col, "mm")
        tx((cx, bar[1]+56), lb, font(10, i==0), col, "mm")

    img.resize((W,H), Image.LANCZOS).save(out)
    print("saved", out)

build(True,  "r66-home-mock-dark.png")
build(False, "r66-home-mock-light.png")
