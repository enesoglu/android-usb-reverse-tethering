"""Draw the phone screens (off.png, on0.png to on8.png) and the speeds on laptop.png with headless Chrome."""
import subprocess,pathlib,os
CHROME=os.environ.get("CHROME",r"C:\Program Files\Google\Chrome\Application\chrome.exe")
here=pathlib.Path(__file__).resolve().parent
css='''@font-face{font-family:H;src:url(../../site/fonts/hanken-grotesk.woff2);font-weight:100 900}
*{box-sizing:border-box;margin:0}body{width:740px;height:1580px;font-family:H;color:#fff;overflow:hidden;padding:120px 44px 0}
.cam{position:absolute;left:350px;top:34px;width:40px;height:40px;border-radius:50%;background:#000}
.t{font-size:208px;font-weight:500;letter-spacing:-.05em;line-height:.9;text-align:center}.d{text-align:center;font-size:38px;margin-top:22px;opacity:.8}
.n{border-radius:44px;padding:34px 38px;margin-top:20px;font-size:37px;line-height:1.25}.n b{display:block;font-weight:600;font-size:41px;margin-bottom:4px}
.s{margin-top:64px}'''
def page(name,bg,body):
    f=here/(name+'.html');f.write_text(f'<meta charset=utf-8><style>{css}body{{background:{bg}}}</style><div class=cam></div>{body}',encoding='utf-8')
    subprocess.run([CHROME,'--headless=new','--disable-gpu','--hide-scrollbars','--allow-file-access-from-files',f'--user-data-dir={here/"prof"}','--window-size=740,1580',f'--screenshot={here/(name+".png")}',f.as_uri()],capture_output=True,check=True)
off='background:#17202c;color:#c9d3df';on='background:#fff;color:#14161a'
page('off','#070b11',f'<div style="color:#8fa0b4"><p class=t>6:58</p><p class=d>Thursday, December 24</p><div class=s><div class=n style="{off}"><b>USB Relay</b>Cable not connected</div></div></div>')
# The phone's speed climbs while the camera pulls back. The last pair matches the laptop.
speeds=[None,(118,96),(287,251),(463,428),(612,590),(741,722),(834,818),(889,880),(912,905)]
for k,pair in enumerate(speeds):
    meter='' if pair is None else f'<div class=n style="{on};padding:44px 38px 48px">'+''.join(f'<p style="font-size:38px;font-weight:600;color:#586070;margin-top:{m}px">{a}</p><p style="font-size:190px;font-weight:600;letter-spacing:-.05em;line-height:1;font-variant-numeric:tabular-nums">{v}<span style="font-size:48px;letter-spacing:0;color:#586070"> Mbps</span></p>' for a,v,m in(('Download',pair[0],0),('Upload',pair[1],40)))+'</div>'
    page(f'on{k}','#9cc4ec',f'<div style="color:#07294f"><p class=t>6:59</p><p class=d>Thursday, December 24</p><div class=s><div class=n style="background:#0B5CAD;color:#fff"><b>Connected to your PC</b>Internet over USB</div>{meter}</div></div>')
# The laptop: cover the old numbers and chart on the app picture and draw new ones.
def line(v):return ' '.join(f'{264+i*618/(len(v)-1):.1f},{579-x*.094:.1f}' for i,x in enumerate(v))
down=[540,640,700,730,770,820,870,905,918,910,902,908,916,920,911,904,909,917,915,908,912];up=[500,600,670,705,745,800,850,890,903,898,890,896,905,908,900,893,897,906,903,899,905]
text=lambda x,y,s,size,color,weight=400,anchor='start':f'<text x="{x}" y="{y}" font-size="{size}" fill="{color}" font-weight="{weight}" text-anchor="{anchor}">{s}</text>'
q,ink='#586070','#14161a'
art='<rect x="250" y="405" width="710" height="205" fill="#fff"/>'
for x,name,value,color in((264,'Download',912,'#0b5cad'),(453,'Upload',905,q)):
    art+=text(x,429,name,14,q)+f'<rect x="{x+(74 if x==264 else 55)}" y="423" width="14" height="3" rx="1.5" fill="{color}"/>'+text(x,459,f'{value}<tspan font-size="14" font-weight="400" fill="{q}" dx="4">Mbps</tspan>',25,ink,600)
art+=text(643,429,'Connected for',14,q)+text(643,459,'12 min',25,ink,600)
for y,label in((485,'1000'),(532,'500'),(579,'0')):art+=f'<path d="M264 {y}H882" stroke="#dfe3e8"/>'+text(926,y+4,label,11,q,400,'end')
art+=f'<polygon points="264,579 {line(down)} 882,579" fill="#0b5cad" opacity=".1"/><polyline points="{line(up)}" fill="none" stroke="{q}" stroke-width="2"/><polyline points="{line(down)}" fill="none" stroke="#0b5cad" stroke-width="2"/>'+text(264,598,'Last 30 seconds, Mbps',11.5,q)
f=here/'laptop.html';f.write_text(f'<meta charset=utf-8><style>@font-face{{font-family:H;src:url(../../site/fonts/hanken-grotesk.woff2);font-weight:100 900}}body{{margin:0;background:url(laptop.png) 0 0/960px 640px}}svg{{display:block;font-family:H}}</style><svg width=960 height=640>{art}</svg>',encoding='utf-8')
subprocess.run([CHROME,'--headless=new','--disable-gpu','--hide-scrollbars','--allow-file-access-from-files',f'--user-data-dir={here/"prof"}','--window-size=960,640',f'--screenshot={here/"laptop-new.png"}',f.as_uri()],capture_output=True,check=True)
os.replace(here/'laptop-new.png',here/'laptop.png')
