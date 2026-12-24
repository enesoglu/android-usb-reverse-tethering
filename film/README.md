# Website film

This folder holds the 3D scene behind the opening film on the project website. The site doesn't need it to run. Use it to change the film.

`scene.py` models the desk, phone, laptop, cable and lights. `film.py` moves them, `stills.py` renders the two cable close-ups, and `tex/make.py` draws the phone screens. `tex/laptop.png` is a picture of the desktop app with sample data; `make.py` redraws its speed numbers and chart.

## Render it

You need Python 3.13 and an NVIDIA GPU with OptiX. The published frames took about half an hour on an RTX 3050. Run these commands from this folder.

```
python -m venv venv
venv/Scripts/python -m pip install bpy==5.3.1 pillow
venv/Scripts/python film.py wide 24 0.5 0 0.45 0.72 1
venv/Scripts/python all.py
venv/Scripts/python stills.py 1 140
venv/Scripts/python pack.py
```

The `film.py` line renders four quick test pictures into `out/`. `all.py` skips frames that already exist, so delete `frames/` after you change the scene. `pack.py` writes the finished WebP files into `site/film/`.

To change the text on the phone or the speeds on the laptop, edit `tex/make.py` and run it. It needs Chrome. Set `CHROME` if Chrome isn't in its usual Windows folder.

`site/share.jpg` is a 1200 by 630 Chrome screenshot of `share.html`, which uses a finished frame.
