# -*- coding: utf-8 -*-
"""r66 首页原型 v4：主卡=旧版 5-seat panel 卡；顺序 主卡→两个半高卡→Today→岗位。"""
from PIL import Image, ImageDraw, ImageFont
PT_W, PT_H, S = 390, 844, 3
F = "/System/Library/Fonts/Supplemental/"
CJK = F + "Hiragino Sans GB.ttc"; LAT = F + "Arial.ttf"; LATB = F + "Arial Bold.ttf"
def font(sz, bold=False, cjk=False): return ImageFont.truetype(CJK if cjk else (LATB if bold else LAT), int(sz*S))
PAL = {
 "dark":  dict(BG=(28,25,23), CARD=(38,34,32), HI=(50,45,42), HAIR=(58,52,48), TXT=(250,248,245), MID=(176,168,160), LOW=(128,120,113), SOFT=(62,41,30), GREEN=(96,170,120), GREEN_BG=(30,52,38)),
 "light": dict(BG=(250,248,245), CARD=(255,255,255), HI=(245,240,235), HAIR=(228,220,212), TXT=(28,25,23), MID=(110,102,96), LOW=(152,144,138), SOFT=(255,236,226), GREEN=(38,120,68), GREEN_BG=(226,244,232)),
}
ACC=(237,120,56)
RINGS=[(60,90,200),(200,120,40),(60,140,80),(200,70,50),(120,80,190)]

def build(mode, industry, out, greet="none"):
    p=PAL[mode]; img=Image.new("RGB",(PT_W*S,PT_H*S),p["BG"]); d=ImageDraw.Draw(img)
    def rr(b,r,fill=None,outline=None,w=1): d.rounded_rectangle([c*S for c in b],radius=r*S,fill=fill,outline=outline,width=max(1,int(w*S)))
    def tx(xy,s,f,fill,anchor="la"): d.text((xy[0]*S,xy[1]*S),s,font=f,fill=fill,anchor=anchor)
    def tw(s,f): return d.textlength(s,font=f)/S

    if greet=="top":
        tx((20,50),"Good evening, Shovon",font(11),p["LOW"])
    rr((20,58,52,90),10,fill=(255,255,255) if mode=="light" else (245,240,236))
    d.line([(27*S,85*S),(36*S,64*S)],fill=(230,80,40),width=3*S)
    d.line([(36*S,64*S),(36*S,85*S)],fill=(120,90,200),width=3*S)
    d.line([(36*S,85*S),(45*S,64*S)],fill=(230,80,40),width=3*S)
    tx((60,62),"NoteToOffer",font(18,True),p["TXT"])
    tx((60,84),"Your experience, translated into offers.",font(9.5),p["MID"])

    y=104
    # A1: 顶部一行行业动态
    if industry=="top":
        rr((16,y,PT_W-16,y+30),10,fill=p["CARD"])
        d.ellipse([26*S,(y+12)*S,32*S,(y+18)*S],fill=ACC)
        tx((40,y+8),"Meta 裁员 20%，同时缩小校招",font(10,cjk=True),p["TXT"])
        tx((PT_W-26,y+9),"行业动态 >",font(8.5,cjk=True),p["LOW"],"ra")
        y+=38

    # 主卡（旧版 5-seat panel 内容）
    h=196; rr((16,y,PT_W-16,y+h),16,fill=p["CARD"],outline=p["HAIR"])
    # 头部：文档图标 + 5-seat panel + 五环
    rr((30,y+18,44,y+32),4,fill=ACC)
    tx((52,y+17),"5-seat panel",font(10,True),p["TXT"])
    for i,c in enumerate(RINGS):
        x=PT_W-30-(4-i)*14-1
        d.ellipse([x*S,(y+17)*S,(x+11)*S,(y+28)*S],outline=c,width=2*S)
    tx((30,y+42),"Software Engineer",font(21,True),p["TXT"])
    tx((30,y+76),"Nov 21 · 2 versions",font(9.5),p["MID"])
    bw=tw("Five-seat review",font(8.5,True))+16
    rr((PT_W-30-bw,y+74,PT_W-30,y+96),10,fill=p["GREEN_BG"])
    tx((PT_W-30-bw/2,y+80),"Five-seat review",font(8.5,True),p["GREEN"],"ma")
    tx((30,y+96),"1 review left this month",font(9.5),p["MID"])
    rr((30,y+118,PT_W-30,y+156),12,fill=ACC)
    tx((PT_W/2,y+137),"Run a new review",font(14,True),(255,255,255),"mm")
    tx((30,y+170),"View current resume ›",font(10,True),ACC)
    y+=h+12

    # 两个半高卡
    wc=(PT_W-32-12)/2; hh=62
    for i,(t,s2) in enumerate([("Resume variants","2 this month"),("Direction discovery","1 this month")]):
        x=16+i*(wc+12)
        rr((x,y,x+wc,y+hh),12,fill=p["CARD"],outline=p["HAIR"])
        rr((x+12,y+11,x+30,y+29),7,fill=p["SOFT"] if i==0 else p["HI"])
        tx((x+12,y+35),t,font(9.5,True),p["TXT"])
        tx((x+12,y+47),s2,font(8),p["MID"])
    y+=hh+12

    # Today（行业动态放这里 = A2）
    th=(158 if greet=="today" else 134) if industry=="today" else (120 if greet=="today" else 100)
    rr((16,y,PT_W-16,y+th),14,fill=p["CARD"])
    if greet=="today":
        tx((28,y+11),"Good evening, Shovon",font(11,True),p["TXT"])
        tx((28,y+28),"3 things to move your resume forward",font(8.5),p["MID"])
        tx((PT_W-28,y+13),"0/3",font(10,True),p["LOW"],"ra")
        ty=y+46
    else:
        tx((28,y+12),"Today",font(11,True),p["TXT"])
        tx((PT_W-28,y+13),"0/3",font(10,True),p["LOW"],"ra")
        ty=y+34
    if industry=="today":
        d.ellipse([28*S,(ty+4)*S,34*S,(ty+10)*S],fill=ACC)
        tx((42,ty),"Meta 裁员 20%，同时缩小校招",font(9.5,cjk=True),p["TXT"])
        tx((PT_W-28,ty+1),"行业 >",font(8.5,cjk=True),p["LOW"],"ra")
        ty+=20
    for i,(task,meta) in enumerate([("Log a brag","4 this week"),("Explore a direction","1 this month"),("Practice one question","1 left")]):
        d.ellipse([28*S,(ty+1)*S,38*S,(ty+11)*S],outline=p["LOW"],width=1*S)
        tx((46,ty-1),task,font(9.5),p["TXT"])
        tx((PT_W-28,ty),meta,font(8),p["LOW"],"ra")
        ty+=17
    y+=th+14

    # 岗位
    tx((16,y),"Roles matched to you",font(12,True),p["TXT"])
    tx((PT_W-16,y+2),"View all ›",font(9.5,True),ACC,"ra")
    jy=y+20
    jobs=[("Stripe","Backend Engineer · Singapore · Visa OK","2h"),
          ("Grab","Software Engineer, Payments · Remote","5h"),
          ("Shopee","Backend Engineer, Order · Singapore","1d"),
          ("Revolut","Java Engineer · Remote (EU) · Visa support","1d")]
    for comp,role,t in jobs:
        rr((16,jy,PT_W-16,jy+50),12,fill=p["CARD"],outline=p["HAIR"])
        rr((28,jy+12,54,jy+38),8,fill=p["HI"])
        tx((41,jy+25),comp[0],font(11,True),p["MID"],"mm")
        tx((62,jy+9),f"{comp} · {role}",font(9,True),p["TXT"])
        tx((62,jy+24),"Matched on Spring Boot, REST API, SQL",font(7.5),p["MID"])
        tx((PT_W-28,jy+9),t,font(7.5),p["LOW"],"ra")
        jy+=56
    tx((PT_W/2,jy+2),"Scroll for 7 more jobs",font(7.5),p["LOW"],"mm")

    bar=(16,PT_H-72,PT_W-16,PT_H-16)
    rr(bar,28,fill=(34,30,28) if mode=="dark" else (255,255,255),outline=p["HAIR"])
    labels=["Home","Resume","Interview","Journal","Me"]; seg=(bar[2]-bar[0])/5
    for i,lb in enumerate(labels):
        cx=bar[0]+seg*(i+.5)
        if i==0: rr((cx-30,bar[1]+5,cx+30,bar[3]-4),22,fill=p["SOFT"])
        col=ACC if i==0 else p["LOW"]
        tx((cx,bar[1]+16),lb[0],font(11,True),col,"mm")
        tx((cx,bar[1]+34),lb,font(7.5,i==0),col,"mm")
    img.resize((PT_W*3,PT_H*3),Image.LANCZOS).save(out); print("saved",out)

build("dark","today","r66-v5-1-no-greeting.png", greet="none")
build("dark","today","r66-v5-2-greeting-in-today.png", greet="today")
build("light","today","r66-v5-2-greeting-in-today-light.png", greet="today")
