"""Render every film frame. Frames that already exist are skipped, so it can be stopped and resumed."""
from film import *
import time
for kind,n in(('wide',180),('tall',140)):
    d=os.path.join(HERE,'frames',kind);os.makedirs(d,exist_ok=True)
    for i in range(n):
        p=os.path.join(d,f'{i:03}.png')
        if os.path.exists(p):continue
        render(kind,i/(n-1),p,1,80)
    print(kind,'done',flush=True)
