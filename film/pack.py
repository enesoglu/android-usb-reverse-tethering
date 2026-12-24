"""Convert the rendered PNG files to the WebP files the site serves."""
import os
from concurrent.futures import ThreadPoolExecutor
from PIL import Image
S=os.path.dirname(os.path.abspath(__file__));W=os.path.join(S,'..','site','film')
def conv(a):
    src,dst,q=a
    if os.path.exists(src):
        try:Image.open(src).convert('RGB').save(dst,quality=q,method=5)
        except OSError:pass
jobs=[]
for k,n,keys in(('wide',180,(0,.455,.72,1)),('tall',140,(0,.455,.72,1))):
    os.makedirs(f'{W}/{k}',exist_ok=True)
    jobs+=[(f'{S}/frames/{k}/{i:03}.png',f'{W}/{k}/{i:03}.webp',82) for i in range(n)]
    jobs+=[(f'{S}/frames/{k}/{round(t*(n-1)):03}.png',f'{W}/{k}-{j+1}.webp',88) for j,t in enumerate(keys)]
jobs+=[(f'{S}/out/{x}.png',f'{W}/{x}.webp',88) for x in('weave','loose')]
with ThreadPoolExecutor(8) as p:list(p.map(conv,jobs))
for d in('wide','tall'):
    f=[os.path.getsize(os.path.join(W,d,x)) for x in os.listdir(f'{W}/{d}')];print(d,len(f),sum(f)//1024,'KB')
