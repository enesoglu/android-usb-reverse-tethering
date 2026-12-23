'use strict';
const $ = id => document.getElementById(id);
const still = matchMedia('(prefers-reduced-motion:reduce)').matches || navigator.connection?.saveData;

/* The film. Frames are pictures, and scrolling decides which one is on screen.
   Without this script, or with reduced motion, the four key pictures show instead. */
if (!still) {
  const FILMS = { wide: 180, tall: 140 };
  const film = $('film'), canvas = $('canvas'), context = canvas.getContext('2d', { alpha: false });
  const shots = [...document.querySelectorAll('.film .shot')], header = document.querySelector('.film header');
  // For each text: start and end of fading in, then start and end of fading out.
  const cues = [[-2, -1, .07, .13], [.27, .33, .455, .485], [.6, .66, .76, .81], [.91, .97, 2, 3]];
  const portrait = matchMedia('(max-aspect-ratio:4/5)');
  const clamp = v => Math.min(1, Math.max(0, v));
  let frames = [], run = 0, at = -1, drawn = null, ticking = false;
  document.documentElement.classList.add('moving');

  function load() {
    const kind = portrait.matches ? 'tall' : 'wide', count = FILMS[kind], mine = ++run, order = [];
    frames = Array(count).fill(null); drawn = null;
    // Every 16th frame first, then the gaps, so fast scrolling works early.
    for (let step = 16; step >= 1; step /= 2) for (let i = 0; i < count; i += step) if (!order.includes(i)) order.push(i);
    const next = async () => {
      while (order.length && mine === run) {
        const i = order.shift(), image = new Image();
        image.src = `film/${kind}/${String(i).padStart(3, '0')}.webp`;
        try { await image.decode(); } catch { continue; }
        if (mine !== run) return;
        frames[i] = image; wake();
      }
    };
    for (let i = 0; i < 6; i++) next();
  }
  function paint() {
    const want = Math.round(at * (frames.length - 1));
    let image = null;
    for (let d = 0; d < frames.length && !image; d++) image = frames[want - d] || frames[want + d];
    if (!image || image === drawn) return;
    const w = canvas.width, h = canvas.height, s = Math.max(w / image.naturalWidth, h / image.naturalHeight);
    context.drawImage(image, (w - image.naturalWidth * s) / 2, (h - image.naturalHeight * s) / 2, image.naturalWidth * s, image.naturalHeight * s);
    if (!drawn) document.documentElement.classList.add('ready');
    drawn = image;
  }
  let last = 0;
  function tick(now) {
    const goal = clamp(-film.getBoundingClientRect().top / (film.offsetHeight - innerHeight));
    const dt = Math.min(50, now - last || 16); last = now;
    at = at < 0 || Math.abs(goal - at) < .0004 ? goal : at + (goal - at) * (1 - Math.exp(-dt / 90));
    paint();
    shots.forEach((shot, i) => {
      const [a, b, c, d] = cues[i], o = Math.min(clamp((at - a) / (b - a)), clamp((d - at) / (d - c)));
      // The menu leaves with the first text, before the phone and laptop pass under it.
      for (const part of i ? [shot] : [shot, header]) { part.style.opacity = o; part.style.visibility = o > .01 ? 'visible' : 'hidden'; }
    });
    if (at === goal) { ticking = false; last = 0; } else requestAnimationFrame(tick);
  }
  function wake() { if (!ticking) { ticking = true; requestAnimationFrame(tick); } }
  function size() {
    const ratio = Math.min(devicePixelRatio, 2), w = Math.round(canvas.clientWidth * ratio), h = Math.round(canvas.clientHeight * ratio);
    if (w !== canvas.width || h !== canvas.height) { canvas.width = w; canvas.height = h; drawn = null; }
    context.imageSmoothingQuality = 'high'; wake();
  }
  new ResizeObserver(size).observe(canvas);
  addEventListener('scroll', wake, { passive: true });
  portrait.addEventListener('change', load);
  size(); load();
}

/* The app window */
{
  const app = $('app');
  const set = back => {
    app.classList.toggle('back', back);
    $('pc').setAttribute('aria-pressed', !back); $('phone').setAttribute('aria-pressed', back);
    $('msg').textContent = back ? 'This PC is using Pixel 8’s internet.' : 'Pixel 8 is using this PC’s internet.';
    $('down').textContent = back ? '46.5' : '80.2'; $('up').textContent = back ? '12.1' : '9.7';
  };
  $('pc').onclick = () => set(false); $('phone').onclick = () => set(true);
}

/* The installer runs on a computer, so a phone gets a way to send the page there. */
if (/Android|iPhone|iPad/.test(navigator.userAgent)) for (const link of document.querySelectorAll('.get')) {
  const button = document.createElement('button');
  button.type = 'button'; button.className = 'button'; button.textContent = 'Send to my computer';
  button.onclick = async () => {
    const url = document.querySelector('link[rel=canonical]').href;
    try {
      if (navigator.share) return await navigator.share({ title: 'USB Relay', url });
      await navigator.clipboard.writeText(url); button.textContent = 'Link copied';
    } catch (error) { if (error.name !== 'AbortError') { $('sent').textContent = 'Open this on your computer: ' + url; $('sent').scrollIntoView({ block: 'center' }); } }
  };
  link.replaceWith(button);
}
