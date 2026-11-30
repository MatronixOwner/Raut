/* Raut — голосовые звонки (WebRTC). Сигнализация идёт через наш WebSocket,
   сам звук — напрямую между участниками (через сервер не проходит).
   Работает в защищённом контексте: https:// либо http://127.0.0.1 / localhost. */
'use strict';

let call = null; // {peerId, peerName, state, pc, local, muted, connected, start, timer, timeout, iceBuf}

function callSupported() {
  return typeof RTCPeerConnection !== 'undefined' &&
    !!(navigator.mediaDevices && navigator.mediaDevices.getUserMedia);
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
    const audio = document.getElementById('call-audio');
    if (audio && e.streams && e.streams[0]) {
      audio.srcObject = e.streams[0];
      audio.play().catch(() => {});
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
  if (notify && call.peerId) wsSend({ type: 'call', data: { action: 'hangup', to: call.peerId } });
  if (call.timeout) clearTimeout(call.timeout);
  if (call.timer) clearInterval(call.timer);
  if (call.pc) { try { call.pc.close(); } catch (e) {} }
  if (call.local) call.local.getTracks().forEach((t) => t.stop());
  const audio = document.getElementById('call-audio');
  if (audio) audio.srcObject = null;
  call = null;
  renderCall();
}

function toggleMute() {
  if (!call || !call.local) return;
  call.muted = !call.muted;
  call.local.getAudioTracks().forEach((t) => { t.enabled = !call.muted; });
  renderCall();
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
      break;
    }
    case 'accept': {
      if (!call || call.peerId !== from || call.state !== 'outgoing') return;
      clearTimeout(call.timeout);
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
    root.innerHTML = `<div class="call-bar active">
      <div class="call-info"><span class="call-ico">${icon('phone', 18)}</span> <b>${name}</b> · ${dur}${call.muted ? ' · ' + icon('mic-off', 14) + ' вы' : ''}</div>
      <div class="call-actions">
        <button class="btn small secondary" id="call-mute">${call.muted ? icon('mic', 15) + ' Включить микрофон' : icon('mic-off', 15) + ' Выключить микрофон'}</button>
        <button class="btn small danger" id="call-hangup">${icon('phone-off', 15)} Завершить</button>
      </div></div>`;
    document.getElementById('call-mute').onclick = toggleMute;
    document.getElementById('call-hangup').onclick = () => endCall(true);
  }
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
