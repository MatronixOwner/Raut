/* Raut — звуки уведомлений. Синтезируются через Web Audio API прямо в браузере:
   никаких внешних файлов (офлайн-первым). Громкость и вкл/выкл хранятся локально.
   В средах без AudioContext (тесты) все функции безопасно ничего не делают. */
'use strict';

(function () {
  const AC = window.AudioContext || window.webkitAudioContext;
  let ctx = null, master = null, ringTimer = null;
  let enabled = localStorage.getItem('raut_sound') !== '0';
  let volume = parseFloat(localStorage.getItem('raut_sound_vol') || '0.6');
  if (!(volume >= 0 && volume <= 1)) volume = 0.6;

  function ensure() {
    if (!AC) return null;
    if (!ctx) {
      try {
        ctx = new AC();
        master = ctx.createGain();
        master.gain.value = volume;
        master.connect(ctx.destination);
      } catch (e) { ctx = null; return null; }
    }
    if (ctx.state === 'suspended') { const p = ctx.resume(); if (p && p.catch) p.catch(() => {}); }
    return ctx;
  }

  // Один короткий тон с плавной огибающей (без щелчков).
  function blip(freq, t0, dur, peak, type) {
    const o = ctx.createOscillator();
    const g = ctx.createGain();
    o.type = type || 'sine';
    o.frequency.setValueAtTime(freq, t0);
    g.gain.setValueAtTime(0.0001, t0);
    g.gain.linearRampToValueAtTime(peak, t0 + 0.012);
    g.gain.exponentialRampToValueAtTime(0.0001, t0 + dur);
    o.connect(g); g.connect(master);
    o.start(t0); o.stop(t0 + dur + 0.03);
  }

  // Последовательность нот: [[частота, длительность, пауза_после], …].
  function seq(notes, peak, type) {
    const c = ensure();
    if (!c || !enabled) return;
    let t = c.currentTime + 0.01;
    for (const [f, d, gap] of notes) { blip(f, t, d, peak, type); t += d + (gap || 0); }
  }

  const SOUNDS = {
    message:    () => seq([[523.25, 0.09, 0.02], [783.99, 0.11, 0]], 0.22),
    connect:    () => seq([[523.25, 0.09, 0.01], [659.25, 0.09, 0.01], [783.99, 0.13, 0]], 0.28),
    disconnect: () => seq([[783.99, 0.09, 0.01], [659.25, 0.09, 0.01], [523.25, 0.14, 0]], 0.26),
    join:       () => seq([[659.25, 0.08, 0.01], [880, 0.11, 0]], 0.24),
    leave:      () => seq([[880, 0.08, 0.01], [659.25, 0.12, 0]], 0.22),
    mute:       () => seq([[440, 0.07, 0.01], [330, 0.1, 0]], 0.22, 'triangle'),
    unmute:     () => seq([[330, 0.07, 0.01], [440, 0.1, 0]], 0.22, 'triangle'),
    share:      () => seq([[783.99, 0.09, 0.01], [1046.5, 0.14, 0]], 0.24),
    error:      () => seq([[330, 0.12, 0.02], [262, 0.16, 0]], 0.24, 'square'),
  };

  function ringOnce() {
    const c = ensure();
    if (!c || !enabled) return;
    const t = c.currentTime + 0.01;
    // Телефонный гудок: две частоты одновременно, 0.8 с.
    blip(440, t, 0.8, 0.18, 'sine');
    blip(480, t, 0.8, 0.18, 'sine');
  }

  function startRing() {
    if (!AC || ringTimer) return;
    ringOnce();
    ringTimer = setInterval(ringOnce, 3000);
  }
  function stopRing() {
    if (ringTimer) { clearInterval(ringTimer); ringTimer = null; }
  }

  function play(name) {
    if (!enabled) return;
    const fn = SOUNDS[name];
    if (fn) { try { fn(); } catch (e) {} }
  }

  function unlock() { ensure(); }

  function setEnabled(v) {
    enabled = !!v;
    localStorage.setItem('raut_sound', enabled ? '1' : '0');
    if (!enabled) stopRing();
    else play('unmute');
  }
  function setVolume(v) {
    volume = Math.max(0, Math.min(1, v));
    localStorage.setItem('raut_sound_vol', String(volume));
    if (master) master.gain.value = volume;
  }

  // Разблокировка звука при первом действии пользователя (политика автоплея).
  const unlockOnce = () => { unlock(); window.removeEventListener('pointerdown', unlockOnce); window.removeEventListener('keydown', unlockOnce); };
  window.addEventListener('pointerdown', unlockOnce);
  window.addEventListener('keydown', unlockOnce);

  window.RautSound = {
    play, startRing, stopRing, unlock,
    setEnabled, setVolume,
    get enabled() { return enabled; },
    get volume() { return volume; },
    test: () => play('connect'),
  };
})();
