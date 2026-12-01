/* Raut — голосовые звонки (WebRTC). Сигнализация идёт через наш WebSocket,
   сам звук — напрямую между участниками (через сервер не проходит).
   Работает в защищённом контексте: https:// либо http://127.0.0.1 / localhost. */
'use strict';

let call = null; // {peerId, peerName, state, pc, local, muted, connected, start, timer, timeout, iceBuf,
                 //  screen, sharing, screenSender, remoteSharing, remoteScreen, screenBig}

function csnd(n) { if (window.RautSound) window.RautSound.play(n); }
function cring(on) { if (window.RautSound) { on ? window.RautSound.startRing() : window.RautSound.stopRing(); } }

function callSupported() {
  return typeof RTCPeerConnection !== 'undefined' &&
    !!(navigator.mediaDevices && navigator.mediaDevices.getUserMedia);
}

function shareSupported() {
  return !!(navigator.mediaDevices && navigator.mediaDevices.getDisplayMedia);
}

async function serverInfo() {
  if (S.serverInfo) return S.serverInfo;
  try {
    const r = await fetch('/api/health');
    S.serverInfo = await r.json();
  } catch (e) { S.serverInfo = {}; }
  return S.serverInfo;
}

// Подсказка: на каком защищённом адресе открыть приложение, чтобы звонок работал.
async function secureContextHint() {
  const info = await serverInfo();
  const port = info.https_port || (location.port ? Number(location.port) + 1 : 8331);
  return 'https://' + location.hostname + ':' + port;
}

function setupPC() {
  call.pc = new RTCPeerConnection({ iceServers: [] }); // локальная сеть: без внешних STUN
  call.pc.onicecandidate = (e) => {
    if (e.candidate && call) {
      wsSend({ type: 'call', data: { action: 'ice', to: call.peerId, candidate: e.candidate } });
    }
  };
  call.pc.ontrack = (e) => {
    if (e.track.kind === 'video') {
      // Демонстрация экрана собеседника.
      if (!call) return;
      call.remoteScreen = (e.streams && e.streams[0]) || new MediaStream([e.track]);
      call.remoteSharing = true;
      renderScreen();
      renderCall();
      e.track.onended = () => {
        if (!call) return;
        call.remoteSharing = false;
        call.remoteScreen = null;
        renderScreen();
        renderCall();
      };
      return;
    }
    const audio = document.getElementById('call-audio');
    if (audio && e.streams && e.streams[0]) {
      audio.srcObject = e.streams[0];
      const p = audio.play();
      if (p && p.catch) p.catch(() => {});
    }
  };
  call.pc.onconnectionstatechange = () => {
    if (!call || !call.pc) return;
    const st = call.pc.connectionState;
    if (st === 'connected') {
      if (!call.connected) {
        call.connected = true;
        call.start = Date.now();
        if (call.timer) clearInterval(call.timer);
        call.timer = setInterval(renderCall, 1000);
        cring(false); csnd('connect');
        renderCall();
      }
    } else if (st === 'failed') {
      toast('Не удалось установить соединение', 'error');
      endCall(false);
    }
  };
}

async function getMic() {
  return navigator.mediaDevices.getUserMedia({
    audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true },
    video: false,
  });
}

/* ---------- Исходящий звонок ---------- */

async function startCall(userId) {
  if (call) { toast('Вы уже в звонке', 'error'); return; }
  if (window.RautVoice && window.RautVoice.active()) { toast('Сначала выйдите из голосовой комнаты'); return; }
  if (!callSupported()) { toast('Этот браузер не поддерживает звонки', 'error'); return; }
  if (!window.isSecureContext) {
    toast('Для звонков откройте защищённый адрес: ' + (await secureContextHint()), 'error');
    return;
  }
  const u = userById(userId);
  call = { peerId: userId, peerName: u.username, state: 'outgoing', iceBuf: [], muted: false, connected: false };
  renderCall();
  try {
    call.local = await getMic();
  } catch (e) {
    toast('Нет доступа к микрофону: ' + e.message, 'error');
    endCall(false);
    return;
  }
  if (!call) return; // пользователь успел отменить
  setupPC();
  call.local.getTracks().forEach((t) => call.pc.addTrack(t, call.local));
  wsSend({ type: 'call', data: { action: 'invite', to: userId } });
  cring(true); // гудок ожидания ответа
  call.timeout = setTimeout(() => {
    if (call && call.state === 'outgoing') { toast('Нет ответа'); endCall(true); }
  }, 45000);
}

/* ---------- Входящий звонок ---------- */

async function acceptCall() {
  if (!call || call.state !== 'incoming') return;
  if (!window.isSecureContext) {
    toast('Для звонков откройте защищённый адрес: ' + (await secureContextHint()), 'error');
    declineCall();
    return;
  }
  try {
    call.local = await getMic();
  } catch (e) {
    toast('Нет доступа к микрофону: ' + e.message, 'error');
    declineCall();
    return;
  }
  setupPC();
  call.local.getTracks().forEach((t) => call.pc.addTrack(t, call.local));
  call.state = 'active';
  wsSend({ type: 'call', data: { action: 'accept', to: call.peerId } });
  renderCall();
}

function declineCall() {
  if (call && call.state === 'incoming') {
    wsSend({ type: 'call', data: { action: 'decline', to: call.peerId } });
  }
  endCall(false);
}

/* ---------- Завершение / микрофон ---------- */

function endCall(notify) {
  if (!call) return;
  cring(false); csnd('disconnect');
  if (notify && call.peerId) wsSend({ type: 'call', data: { action: 'hangup', to: call.peerId } });
  if (call.timeout) clearTimeout(call.timeout);
  if (call.timer) clearInterval(call.timer);
  if (call.pc) { try { call.pc.close(); } catch (e) {} }
  if (call.local) call.local.getTracks().forEach((t) => t.stop());
  if (call.screen) call.screen.getTracks().forEach((t) => t.stop());
  const audio = document.getElementById('call-audio');
  if (audio) audio.srcObject = null;
  call = null;
  renderCall();
  renderScreen();
}

function toggleMute() {
  if (!call || !call.local) return;
  call.muted = !call.muted;
  call.local.getAudioTracks().forEach((t) => { t.enabled = !call.muted; });
  csnd(call.muted ? 'mute' : 'unmute');
  renderCall();
}

/* ---------- Демонстрация экрана ---------- */

// Повторное согласование соединения (добавили/убрали видеодорожку).
async function renegotiate() {
  if (!call || !call.pc) return;
  const offer = await call.pc.createOffer();
  await call.pc.setLocalDescription(offer);
  wsSend({ type: 'call', data: { action: 'offer', to: call.peerId, sdp: call.pc.localDescription } });
}

async function startShare() {
  if (!call || call.state !== 'active') return;
  if (!call.connected) { toast('Дождитесь соединения со собеседником'); return; }
  if (call.sharing) return;
  if (call.remoteSharing) { toast('Собеседник уже показывает экран — одновременно можно только одному'); return; }
  if (!shareSupported()) { toast('Этот браузер не поддерживает демонстрацию экрана', 'error'); return; }
  let stream;
  try {
    stream = await navigator.mediaDevices.getDisplayMedia({ video: { frameRate: 30 }, audio: false });
  } catch (e) {
    if (e && e.name === 'NotAllowedError') return; // пользователь закрыл выбор окна
    toast('Не удалось начать показ: ' + e.message, 'error');
    return;
  }
  if (!call || call.state !== 'active') { stream.getTracks().forEach((t) => t.stop()); return; }
  const track = stream.getVideoTracks()[0];
  if (!track) { stream.getTracks().forEach((t) => t.stop()); return; }
  call.screen = stream;
  call.sharing = true;
  csnd('share');
  track.onended = () => stopShare(); // пользователь нажал «Остановить» в браузере
  try {
    call.screenSender = call.pc.addTrack(track, stream);
    await renegotiate();
  } catch (e) {
    toast('Ошибка демонстрации: ' + e.message, 'error');
    stopShare();
    return;
  }
  wsSend({ type: 'call', data: { action: 'share', to: call.peerId, on: true } });
  renderCall();
  renderScreen();
}

async function stopShare() {
  if (!call || !call.sharing) return;
  call.sharing = false;
  if (call.screen) { call.screen.getTracks().forEach((t) => t.stop()); call.screen = null; }
  const sender = call.screenSender;
  call.screenSender = null;
  wsSend({ type: 'call', data: { action: 'share', to: call.peerId, on: false } });
  if (sender && call.pc) {
    try { call.pc.removeTrack(sender); await renegotiate(); } catch (e) {}
  }
  renderCall();
  renderScreen();
}

function flushIce() {
  if (!call || !call.pc) return;
  call.iceBuf.forEach((c) => call.pc.addIceCandidate(c).catch(() => {}));
  call.iceBuf = [];
}

/* ---------- Сигнальные события от сервера ---------- */

async function handleCallEvent(d) {
  const from = d.from;
  switch (d.action) {
    case 'invite': {
      if (call) { wsSend({ type: 'call', data: { action: 'busy', to: from } }); return; }
      call = { peerId: from, peerName: d.from_name || userById(from).username, state: 'incoming', iceBuf: [], muted: false, connected: false };
      renderCall();
      cring(true); // входящий звонок — гудок
      break;
    }
    case 'accept': {
      if (!call || call.peerId !== from || call.state !== 'outgoing') return;
      clearTimeout(call.timeout);
      cring(false);
      call.state = 'active';
      renderCall();
      try {
        const offer = await call.pc.createOffer();
        await call.pc.setLocalDescription(offer);
        wsSend({ type: 'call', data: { action: 'offer', to: from, sdp: call.pc.localDescription } });
      } catch (e) { toast('Ошибка звонка: ' + e.message, 'error'); endCall(true); }
      break;
    }
    case 'offer': {
      if (!call || call.peerId !== from || !call.pc) return;
      try {
        await call.pc.setRemoteDescription(d.sdp);
        flushIce();
        const answer = await call.pc.createAnswer();
        await call.pc.setLocalDescription(answer);
        wsSend({ type: 'call', data: { action: 'answer', to: from, sdp: call.pc.localDescription } });
      } catch (e) { toast('Ошибка звонка: ' + e.message, 'error'); endCall(true); }
      break;
    }
    case 'answer': {
      if (!call || call.peerId !== from || !call.pc) return;
      try { await call.pc.setRemoteDescription(d.sdp); flushIce(); } catch (e) {}
      break;
    }
    case 'ice': {
      if (!call || call.peerId !== from || !call.pc) return;
      if (call.pc.remoteDescription) {
        try { await call.pc.addIceCandidate(d.candidate); } catch (e) {}
      } else {
        call.iceBuf.push(d.candidate);
      }
      break;
    }
    case 'share':
      if (call && call.peerId === from) {
        call.remoteSharing = !!d.on;
        if (!d.on) call.remoteScreen = null;
        renderCall();
        renderScreen();
      }
      break;
    case 'decline':
      if (call && call.peerId === from) { toast('Звонок отклонён'); endCall(false); }
      break;
    case 'busy':
      if (call && call.peerId === from) { toast('Собеседник уже разговаривает'); endCall(false); }
      break;
    case 'unavailable':
      if (call && call.peerId === from) { toast('Собеседник не в сети'); endCall(false); }
      break;
    case 'hangup':
      if (call && call.peerId === from) { toast('Звонок завершён'); endCall(false); }
      break;
  }
}

/* ---------- Панель звонка ---------- */

function renderCall() {
  const root = document.getElementById('call-root');
  if (!root) return;
  if (!call) { root.innerHTML = ''; return; }
  const name = esc(call.peerName);
  if (call.state === 'incoming') {
    root.innerHTML = `<div class="call-bar incoming">
      <div class="call-info"><span class="call-ico">${icon('phone', 18)}</span> Входящий звонок · <b>${name}</b></div>
      <div class="call-actions">
        <button class="btn small" id="call-accept">${icon('phone', 15)} Принять</button>
        <button class="btn small danger" id="call-decline">${icon('phone-off', 15)} Отклонить</button>
      </div></div>`;
    document.getElementById('call-accept').onclick = acceptCall;
    document.getElementById('call-decline').onclick = declineCall;
  } else if (call.state === 'outgoing') {
    root.innerHTML = `<div class="call-bar">
      <div class="call-info"><span class="call-ico">${icon('phone', 18)}</span> Звоним · <b>${name}</b>…</div>
      <div class="call-actions"><button class="btn small danger" id="call-cancel">${icon('phone-off', 15)} Отменить</button></div></div>`;
    document.getElementById('call-cancel').onclick = () => endCall(true);
  } else {
    let dur = 'соединение…';
    if (call.connected && call.start) {
      const s = Math.floor((Date.now() - call.start) / 1000);
      dur = String(Math.floor(s / 60)).padStart(2, '0') + ':' + String(s % 60).padStart(2, '0');
    }
    const shareBtn = call.sharing
      ? `<button class="btn small" id="call-share">${icon('monitor', 15)} Остановить показ</button>`
      : `<button class="btn small secondary" id="call-share" ${shareSupported() && !call.remoteSharing ? '' : 'disabled'}
          title="${!shareSupported() ? 'Браузер не поддерживает демонстрацию' : call.remoteSharing ? 'Собеседник уже показывает экран' : 'Показать свой экран собеседнику'}">${icon('monitor', 15)} Показать экран</button>`;
    root.innerHTML = `<div class="call-bar active">
      <div class="call-info"><span class="call-ico">${icon('phone', 18)}</span> <b>${name}</b> · ${dur}${call.muted ? ' · ' + icon('mic-off', 14) + ' вы' : ''}${call.remoteSharing ? ' · ' + icon('monitor', 14) + ' показ экрана' : ''}</div>
      <div class="call-actions">
        ${shareBtn}
        <button class="btn small secondary" id="call-mute">${call.muted ? icon('mic', 15) + ' Включить микрофон' : icon('mic-off', 15) + ' Выключить микрофон'}</button>
        <button class="btn small danger" id="call-hangup">${icon('phone-off', 15)} Завершить</button>
      </div></div>`;
    document.getElementById('call-share').onclick = () => { call && call.sharing ? stopShare() : startShare(); };
    document.getElementById('call-mute').onclick = toggleMute;
    document.getElementById('call-hangup').onclick = () => endCall(true);
  }
}

/* ---------- Панель демонстрации экрана ---------- */

function renderScreen() {
  const root = document.getElementById('screen-root');
  if (!root) return;
  const stream = call ? (call.sharing ? call.screen : call.remoteSharing ? call.remoteScreen : null) : null;
  if (!call || !stream) { root.innerHTML = ''; return; }
  const who = call.sharing ? 'вы показываете' : esc(call.peerName) + ' показывает';
  root.innerHTML = `<div class="screen-panel ${call.screenBig ? 'big' : ''}">
    <div class="screen-head">
      <span class="screen-title">${icon('monitor', 16)} Демонстрация экрана · ${who}</span>
      <span class="screen-actions">
        <button class="btn small secondary" id="screen-size">${call.screenBig ? 'Свернуть' : 'Развернуть'}</button>
        ${call.sharing ? '<button class="btn small danger" id="screen-stop">' + icon('x', 14) + ' Остановить</button>' : ''}
      </span>
    </div>
    <video id="screen-video" autoplay playsinline muted></video>
  </div>`;
  const video = root.querySelector('#screen-video');
  video.srcObject = stream;
  const p = video.play();
  if (p && p.catch) p.catch(() => {});
  const toggleSize = () => { if (call) { call.screenBig = !call.screenBig; renderScreen(); } };
  root.querySelector('#screen-size').onclick = toggleSize;
  video.onclick = toggleSize;
  const stopBtn = root.querySelector('#screen-stop');
  if (stopBtn) stopBtn.onclick = stopShare;
}

/* Доступ из app.js (загружается раньше call.js). */
window.RautCall = {
  handleEvent: handleCallEvent,
  start: startCall,
  active: () => !!call,
  onPresence: (d) => {
    if (call && call.peerId === d.user_id && !d.online) {
      toast('Собеседник вышел из сети');
      endCall(false);
    }
  },
};
