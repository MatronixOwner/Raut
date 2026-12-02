/* Raut — звуки уведомлений. Реальные записанные звуки (Kenney «Interface Sounds»,
   CC0 — см. sounds/CREDITS.txt), а не синтез. Файлы встроены в приложение и
   раздаются локально (офлайн-первым). Декодируются в буферы Web Audio и играют
   через общий регулятор громкости. Громкость и вкл/выкл хранятся локально.
   В средах без AudioContext (тесты) все функции безопасно ничего не делают. */
'use strict';

(function () {
  const AC = window.AudioContext || window.webkitAudioContext;
  let ctx = null, master = null, ringTimer = null;
  let enabled = localStorage.getItem('raut_sound') !== '0';
  let volume = parseFloat(localStorage.getItem('raut_sound_vol') || '0.6');
  if (!(volume >= 0 && volume <= 1)) volume = 0.6;

  // Встроенные звуковые файлы (CC0 Kenney). Раздаются тем же сервером.
  const FILES = {
    message: '/sounds/message.wav',
    connect: '/sounds/connect.wav',
    disconnect: '/sounds/disconnect.wav',
    join: '/sounds/join.wav',
    leave: '/sounds/leave.wav',
    mute: '/sounds/mute.wav',
    unmute: '/sounds/unmute.wav',
    share: '/sounds/share.wav',
    error: '/sounds/error.wav',
    ring: '/sounds/ring.wav',
  };
  const buffers = {};  // имя -> AudioBuffer (декодированный)
  const loading = {};  // имя -> Promise загрузки (чтобы не качать дважды)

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

  // Загрузка и декодирование файла в буфер (кэшируется). Без AudioContext — null.
  function loadBuffer(name) {
    if (buffers[name]) return Promise.resolve(buffers[name]);
    if (loading[name]) return loading[name];
    const c = ensure();
    if (!c || !FILES[name]) return Promise.resolve(null);
    loading[name] = fetch(FILES[name])
      .then((r) => { if (!r.ok) throw new Error('http ' + r.status); return r.arrayBuffer(); })
      .then((ab) => c.decodeAudioData(ab))
      .then((buf) => { buffers[name] = buf; return buf; })
      .catch(() => { delete loading[name]; return null; });
    return loading[name];
  }

  function playBuffer(buf) {
    const c = ensure();
    if (!c || !buf) return;
    try {
      const src = c.createBufferSource();
      src.buffer = buf;
      src.connect(master);
      src.start(0);
    } catch (e) {}
  }

  function play(name) {
    if (!enabled || !FILES[name]) return;
    loadBuffer(name).then((buf) => { if (buf && enabled) playBuffer(buf); });
  }

  // Входящий звонок: приятный сигнал повторяется, пока не ответят/отклонят.
  function startRing() {
    if (!AC || ringTimer) return;
    const ring = () => { if (enabled) play('ring'); };
    ring();
    ringTimer = setInterval(ring, 2500);
  }
  function stopRing() {
    if (ringTimer) { clearInterval(ringTimer); ringTimer = null; }
  }

  // Разблокировка звука при первом действии пользователя (политика автоплея)
  // и предзагрузка всех буферов, чтобы первый сигнал звучал без задержки.
  function unlock() {
    if (!ensure()) return;
    Object.keys(FILES).forEach((n) => { loadBuffer(n); });
  }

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

  const unlockOnce = () => { unlock(); window.removeEventListener('pointerdown', unlockOnce); window.removeEventListener('keydown', unlockOnce); };
  window.addEventListener('pointerdown', unlockOnce);
  window.addEventListener('keydown', unlockOnce);

  // Измеритель громкости потока: вызывает onSpeaking(true/false), когда участник
  // начинает/перестаёт говорить (для зелёной подсветки плитки). Без AudioContext
  // (тесты) — безопасная заглушка.
  let meterCtx = null;
  function meter(stream, onSpeaking) {
    if (!AC || !stream || !stream.getAudioTracks || stream.getAudioTracks().length === 0) {
      return () => {};
    }
    try {
      if (!meterCtx) meterCtx = new AC();
      if (meterCtx.state === 'suspended') { const p = meterCtx.resume(); if (p && p.catch) p.catch(() => {}); }
      const src = meterCtx.createMediaStreamSource(stream);
      const an = meterCtx.createAnalyser();
      an.fftSize = 512;
      src.connect(an);
      const buf = new Uint8Array(an.fftSize);
      let speaking = false, quiet = 0;
      const timer = setInterval(() => {
        an.getByteTimeDomainData(buf);
        let sum = 0;
        for (let i = 0; i < buf.length; i++) { const v = (buf[i] - 128) / 128; sum += v * v; }
        const rms = Math.sqrt(sum / buf.length);
        if (!speaking && rms > 0.07) { speaking = true; quiet = 0; onSpeaking(true); }
        else if (speaking) {
          if (rms < 0.04) { quiet++; if (quiet > 4) { speaking = false; onSpeaking(false); } }
          else quiet = 0;
        }
      }, 90);
      return () => { clearInterval(timer); try { src.disconnect(); } catch (e) {} if (speaking) onSpeaking(false); };
    } catch (e) { return () => {}; }
  }

  window.RautSound = {
    play, startRing, stopRing, unlock, meter,
    setEnabled, setVolume,
    get enabled() { return enabled; },
    get volume() { return volume; },
    test: () => play('connect'),
  };
})();
