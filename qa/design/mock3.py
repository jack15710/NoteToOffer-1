# -*- coding: utf-8 -*-
"""r66 首页原型图 v3：按 iPhone 390x844pt 排版，3x 输出 1170x2532。"""
from PIL import Image, ImageDraw, ImageFont

PT_W, PT_H, S = 390, 844, 3
F = "/System/Library/Fonts/Supplemental/"
CJK = F + "Hiragino Sans GB.ttc"; LAT = F + "Arial.ttf"; LATB = F + "Arial Bold.ttf"

def font(size, bold=False, cjk=False):
    return ImageFont.truetype(CJK if cjk else (LATB if bold else LAT), int(size*S))

PAL = {
 "dark":  dict(BG=(28,25,23), CARD=(38,34,32), HI=(50,45,42), HAIR=(58,52,48),
               TXT=(250,248,245), MID=(176,168,160), LOW=(128,120,113), SOFT=(62,41,30), LOGO=(245,240,236)),
 "light": dict(BG=(250,248,245), CARD=(255,255,255), HI=(245,240,235), HAIR=(228,220,212),
               TXT=(28,25,23), MID=(110,102,96), LOW=(152,144,138), SOFT=(255,236,226), LOGO=(255,255,255)),
}
ACC = (237,120,56)

def build(mode, out):
    p = PAL[mode]
    img = Image.new("RGB", (PT_W*S, PT_H*S), p["BG"]); d = ImageDraw.Draw(img)
    def rr(box, r, fill=None, outline=None, w=1):
        d.rounded_rectangle([c*S for c in box], radius=r*S, fill=fill, outline=outline, width=max(1,int(w*S)))
    def tx(xy, s, f, fill, anchor="la"):
        d.text((xy[0]*S, xy[1]*S), s, font=f, fill=fill, anchor=anchor)
    def tw(s, f): return d.textlength(s, font=f)/S

    # 问候
    tx((20, 54), "Good evening, Shovon", font(12), p["LOW"])
    # 品牌行
    rr((20, 76, 54, 110), 11, fill=p["LOGO"])
    d.line([(28*S,104*S),(38*S,82*S)], fill=(230,80,40), width=3*S)
    d.line([(38*S,82*S),(38*S,104*S)], fill=(120,90,200), width=3*S)
    d.line([(38*S,104*S),(48*S,82*S)], fill=(230,80,40), width=3*S)
    tx((62, 79), "NoteToOffer", font(19, True), p["TXT"])
    tx((62, 102), "Your experience, translated into offers.", font(10), p["MID"])

    # 行业动态 3 条
    y = 126; h = 92
    rr((16, y, PT_W-16, y+h), 14, fill=p["CARD"])
    tx((28, y+11), "INDUSTRY RADAR", font(9, True), p["LOW"])
    tx((PT_W-28, y+11), "3 new today", font(9), p["LOW"], "ra")
    rows = [("Meta","裁员 20%，同时缩小校招","TechCrunch · 2h"),
            ("TikTok","休斯顿扩招 50%","Reuters · 5h"),
            ("SpaceX","Starship 业务扩招 3000 人","Bloomberg · 8h")]
    ry = y+27
    for comp, line, src in rows:
        d.ellipse([28*S, (ry+5)*S, 34*S, (ry+11)*S], fill=ACC)
        tx((40, ry), comp, font(11, True), p["TXT"]); wc = tw(comp, font(11, True))
        tx((40+wc+7, ry), line, font(11, cjk=True), p["TXT"])
        tx((PT_W-28, ry+1), src, font(8), p["LOW"], "ra")
        ry += 21

    # 主卡
    y = 230; h = 178
    rr((16, y, PT_W-16, y+h), 16, fill=p["CARD"], outline=p["HAIR"])
    rr((30, y+16, 62, y+48), 10, fill=p["SOFT"])
    rr((40, y+26, 52, y+38), 4, outline=ACC, w=1)
    d.line([(42*S,(y+31)*S),(50*S,(y+31)*S)], fill=ACC, width=1*S)
    tx((74, y+15), "CURRENT RESUME", font(8.5, True), ACC)
    tx((74, y+30), "Backend / Microservices Engineer", font(15, True), p["TXT"])
    tx((74, y+52), "3 versions · Updated Nov 22 · 10 jobs matched", font(9), p["MID"])
    rr((30, y+74, PT_W-30, y+112), 12, fill=ACC)
    tx((PT_W/2, y+93), "View current resume", font(13, True), (255,255,255), "mm")
    rr((30, y+120, PT_W-30, y+158), 12, outline=p["HAIR"], w=1)
    tx((PT_W/2, y+139), "Start a new review", font(13, True), ACC, "mm")

    # 今天一行
    y = 420; h = 38
    rr((16, y, PT_W-16, y+h), 12, fill=p["CARD"])
    tx((28, y+7), "Today", font(10.5, True), p["TXT"])
    tx((74, y+8), "Log a brag · Explore a direction · Practice one question", font(9), p["MID"])
    tx((PT_W-28, y+12), "0/3", font(10, True), p["LOW"], "ra")

    # 两个入口
    y = 468; h = 58; wc2 = (PT_W-32-12)/2
    for i,(t,s) in enumerate([("Resume variants","2 this month"), ("Direction discovery","1 this month")]):
        x = 16 + i*(wc2+12)
        rr((x, y, x+wc2, y+h), 12, fill=p["CARD"], outline=p["HAIR"])
        rr((x+12, y+10, x+30, y+28), 7, fill=p["SOFT"] if i==0 else (p["HI"]))
        tx((x+12, y+33), t, font(10, True), p["TXT"])
        tx((x+12, y+45), s, font(8), p["MID"])

    # 岗位
    y = 544
    tx((16, y), "Roles matched to you", font(12, True), p["TXT"])
    tx((PT_W-16, y+2), "View all ›", font(9.5, True), ACC, "ra")
    jobs = [("Stripe","Backend Engineer · Singapore · Visa OK","2h"),
            ("Grab","Software Engineer, Payments · Remote","5h"),
            ("Shopee","Backend Engineer, Order · Singapore","1d")]
    jy = y+20
    for comp, role, t in jobs:
        rr((16, jy, PT_W-16, jy+52), 12, fill=p["CARD"], outline=p["HAIR"])
        rr((28, jy+13, 54, jy+39), 8, fill=p["HI"])
        tx((41, jy+26), comp[0], font(11, True), p["MID"], "mm")
        tx((62, jy+9), f"{comp} · {role}", font(9.5, True), p["TXT"])
        tx((62, jy+24), "Matched on Spring Boot, REST API, SQL", font(8), p["MID"])
        tx((PT_W-28, jy+9), t, font(8), p["LOW"], "ra")
        jy += 58
    tx((PT_W/2, jy+6), "Scroll for 7 more jobs", font(8), p["LOW"], "mm")

    # 底部浮岛
    bar = (16, PT_H-74, PT_W-16, PT_H-18)
    rr(bar, 28, fill=(34,30,28) if mode=="dark" else (255,255,255), outline=p["HAIR"])
    labels = ["Home","Resume","Interview","Journal","Me"]
    seg = (bar[2]-bar[0])/5
    for i,lb in enumerate(labels):
        cx = bar[0]+seg*(i+.5)
        if i == 0: rr((cx-30, bar[1]+5, cx+30, bar[3]-4), 22, fill=p["SOFT"])
        col = ACC if i==0 else p["LOW"]
        tx((cx, bar[1]+18), lb[0], font(12, True), col, "mm")
        tx((cx, bar[1]+36), lb, font(7.5, i==0), col, "mm")

    img.resize((PT_W*3, PT_H*3), Image.LANCZOS).save(out)
    print("saved", out)

build("dark",  "r66-home-v3-dark.png")
build("light", "r66-home-v3-light.png")
