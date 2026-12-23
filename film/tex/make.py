"""Draw the phone screens (off.png, on0.png to on4.png) with headless Chrome."""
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
page('off','#070b11',f'<div style="color:#8fa0b4"><p class=t>6:58</p><p class=d>Thursday, December 24</p><div class=s><div class=n style="{off}"><b>No internet</b>Wi-Fi and mobile data aren’t available</div></div></div>')
msgs=[('Mum','Did you get home okay?'),('Weekend trip','47 new messages'),('Photos','214 photos backed up'),('Podcasts','3 new episodes downloaded')]
for k in range(0,5):
    items=[f'<div class=n style="background:#0B5CAD;color:#fff"><b>Connected to your PC</b>Internet is coming through the USB cable.</div>']+[f'<div class=n style="{on}"><b>{a}</b>{b}</div>' for a,b in msgs[:k]]
    page(f'on{k}','#9cc4ec','<div style="color:#07294f"><p class=t>6:59</p><p class=d>Thursday, December 24</p><div class=s>'+''.join(items)+'</div></div>')
