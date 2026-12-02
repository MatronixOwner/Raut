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
  if (call.local) call.localMeter = meterStream(call.local, S.me.id);
  call.pc = new RTCPeerConnection({ iceServers: [] }); // локальная сеть: без внешних STUN
  call.pc.onicecandidate = (e) => {
    if (e.candidate && call) {
      wsSend({ type: 'call', data: { action: 'ice', to: call.peerId, candidate: e.candidate } });
    }
  };
  call.pc.ontrack = (e) => {
    if (!call) return;
    const stream = (e.streams && e.streams[0]) || new MediaStream([e.track]);
    // Поток экрана опознаём по streamId из сигнализации (порядок дорожек не важен).
    const isScreen = call.screenStreamId && stream.id === call.screenStreamId;
    if (e.track.kind === 'video' || isScreen) {
      if (e.track.kind === 'video') {
        // Видео демонстрации — в плитку (звук идёт отдельным элементом).
        call.remoteScreen = stream;
        if (!call.screenStreamId) call.screenStreamId = stream.id;
        call.remoteSharing = true;
        e.track.onended = () => {
          if (!call) return;
          call.remoteSharing = false;
          call.remoteScreen = null;
          renderScreen();
          renderCall();
        };
        renderScreen();
        renderCall();
      } else {
        // Звук демонстрации — отдельный аудио-элемент (как микрофон).
        playScreenAudio(stream);
      }
      return;
    }
    // Микрофон собеседника.
    const audio = document.getElementById('call-audio');
    if (audio) {
      audio.srcObject = stream;
      const p = audio.play();
      if (p && p.catch) p.catch(() => {});
      if (call.remoteMeter) call.remoteMeter();
      call.remoteMeter = meterStream(stream, call.peerId);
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
        // Обновляем только счётчик времени, не перерисовывая плитки видео.
        call.timer = setInterval(() => {
          const el = document.querySelector('#call-root .vr-count');
          if (el && call && call.connected && call.start) {
            const s = Math.floor((Date.now() - call.start) / 1000);
            el.textContent = String(Math.floor(s / 60)).padStart(2, '0') + ':' + String(s % 60).padStart(2, '0');
          }
        }, 1000);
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
  if (call.localMeter) call.localMeter();
  if (call.remoteMeter) call.remoteMeter();
  if (notify && call.peerId) wsSend({ type: 'call', data: { action: 'hangup', to: call.peerId } });
  if (call.timeout) clearTimeout(call.timeout);
  if (call.timer) clearInterval(call.timer);
  if (call.pc) { try { call.pc.close(); } catch (e) {} }
  if (call.local) call.local.getTracks().forEach((t) => t.stop());
  if (call.screen) call.screen.getTracks().forEach((t) => t.stop());
  const audio = document.getElementById('call-audio');
  if (audio) audio.srcObject = null;
  const screenAudio = document.getElementById('screen-audio');
  if (screenAudio) screenAudio.srcObject = null;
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
    // Захват 1080p60 + звук экрана/вкладки (если система его даёт).
    stream = await navigator.mediaDevices.getDisplayMedia(screenCaptureConstraints());
  } catch (e) {
    if (e && e.name === 'NotAllowedError') return; // пользователь закрыл выбор окна
    toast('Не удалось начать показ: ' + e.message, 'error');
    return;
  }
  if (!call || call.state !== 'active') { stream.getTracks().forEach((t) => t.stop()); return; }
  const track = stream.getVideoTracks()[0];
  if (!track) { stream.getTracks().forEach((t) => t.stop()); return; }
  hintScreenTrack(stream);
  call.screen = stream;
  call.sharing = true;
  call.shareAudioMuted = false;
  call.shareHasAudio = stream.getAudioTracks().length > 0;
  csnd('share');
  track.onended = () => stopShare(); // пользователь нажал «Остановить» в браузере
  try {
    // Отправляем все дорожки потока: видео и (если есть) звук экрана.
    call.screenSenders = stream.getTracks().map((t) => call.pc.addTrack(t, stream));
    await renegotiate();
    // 1080p60: высокий битрейт, без даунскейла. После setLocalDescription
    // список encodings гарантированно готов — параметры точно применятся.
    await tuneScreenSenders(call.screenSenders);
  } catch (e) {
    toast('Ошибка демонстрации: ' + e.message, 'error');
    stopShare();
    return;
  }
  wsSend({ type: 'call', data: { action: 'share', to: call.peerId, on: true, audio: call.shareHasAudio, streamId: stream.id } });
  if (call.shareHasAudio) toast('Звук экрана передаётся. Выключить его можно кнопкой динамика на панели звонка.');
  else toast('Экран передаётся без звука. Чтобы передать звук, при выборе экрана отметьте «Поделиться звуком» / «Share audio».');
  renderCall();
  renderScreen();
}

async function stopShare() {
  if (!call || !call.sharing) return;
  call.sharing = false;
  call.shareHasAudio = false;
  if (call.screen) { call.screen.getTracks().forEach((t) => t.stop()); call.screen = null; }
  const senders = call.screenSenders || (call.screenSender ? [call.screenSender] : []);
  call.screenSenders = null;
  call.screenSender = null;
  wsSend({ type: 'call', data: { action: 'share', to: call.peerId, on: false } });
  if (senders.length && call.pc) {
    try { senders.forEach((s) => call.pc.removeTrack(s)); await renegotiate(); } catch (e) {}
  }
  renderCall();
  renderScreen();
}

// Выключить/включить звук своей демонстрации (для показывающего).
// Отключает аудиодорожки захвата — собеседник перестаёт слышать звук экрана.
function toggleShareAudio() {
  if (!call || !call.sharing || !call.screen) return;
  const tracks = call.screen.getAudioTracks();
  if (!tracks.length) { toast('В этой демонстрации нет звука'); return; }
  call.shareAudioMuted = !call.shareAudioMuted;
  tracks.forEach((t) => { t.enabled = !call.shareAudioMuted; });
  csnd(call.shareAudioMuted ? 'mute' : 'unmute');
  renderCall();
}

// Звук демонстрации собеседника играет через отдельный аудио-элемент.
function playScreenAudio(stream) {
  if (!call) return;
  call.remoteScreenAudio = stream.getAudioTracks().length > 0;
  const el = document.getElementById('screen-audio');
  if (el) {
    el.srcObject = stream;
    el.muted = !!call.screenLocalMuted;
    const p = el.play();
    if (p && p.catch) p.catch(() => {});
  }
  renderCall();
}

// Выключить/включить звук чужой демонстрации локально (для смотрящего).
// Не влияет на показывающего — mute отдельного аудио-элемента у нас.
function toggleScreenLocalAudio() {
  if (!call) return;
  call.screenLocalMuted = !call.screenLocalMuted;
  const el = document.getElementById('screen-audio');
  if (el) el.muted = call.screenLocalMuted;
  csnd(call.screenLocalMuted ? 'mute' : 'unmute');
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
        call.remoteScreenAudio = !!d.on && !!d.audio;
        if (d.on) {
          call.screenStreamId = d.streamId || null;
        } else {
          call.remoteScreen = null;
          call.screenStreamId = null;
          const el = document.getElementById('screen-audio');
          if (el) el.srcObject = null;
        }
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

/* ---------- Окно звонка (такое же, как голосовая комната) ---------- */

function callTileHTML(uid, name, avatar, o) {
  const isMe = uid === S.me.id;
  const ava = o.videoStream ? ''
    : (avatar ? `<img class="vr-ava" src="${esc(avatar)}" alt="">`
       : `<div class="vr-ava vr-ava-letter" style="background:${colorFor(uid)}">${esc(initials(name))}</div>`);
  // Видео всегда без звука: звук демонстрации идёт отдельным аудио-элементом.
  const video = o.videoStream ? `<video class="vr-video" data-uid="${uid}" autoplay playsinline muted></video>` : '';
  return `<div class="vr-tile ${o.big ? 'big' : ''} ${o.sharing ? 'sharing' : ''}" data-uid="${uid}" data-muted="${o.muted ? 1 : 0}">
    ${video}${ava}
    <div class="vr-name">${o.muted ? icon('mic-off', 13) : icon('mic', 13)} ${esc(name)}${isMe ? ' (вы)' : ''}</div>
  </div>`;
}

function callPeople() {
  const peer = userById(call.peerId);
  return [
    [S.me.id, { name: S.me.username, avatar: S.me.avatar_url, muted: call.muted, sharing: call.sharing, videoStream: call.sharing ? call.screen : null }],
    [call.peerId, { name: call.peerName, avatar: peer.avatar_url, muted: false, sharing: call.remoteSharing, videoStream: call.remoteSharing ? call.remoteScreen : null, videoMuted: !!call.screenLocalMuted }],
  ];
}

function renderCall() {
  const root = document.getElementById('call-root');
  if (!root) return;
  if (!call || call.minimized) { root.innerHTML = ''; root.classList.add('hidden'); renderCallMini(); return; }
  root.classList.remove('hidden');
  renderCallMini();
  const name = esc(call.peerName);

  if (call.state === 'incoming') {
    const peer = userById(call.peerId);
    const ava = peer.avatar_url ? `<img class="vr-ava" src="${esc(peer.avatar_url)}" alt="">`
      : `<div class="vr-ava vr-ava-letter" style="background:${colorFor(call.peerId)}">${esc(initials(call.peerName))}</div>`;
    root.innerHTML = `<div class="vr-window"><div class="call-incoming">
      <div class="ci-ava">${ava}</div>
      <div class="ci-name">${name}</div>
      <div class="ci-sub">${icon('phone', 15)} Входящий звонок…</div>
      <div class="ci-actions">
        <button class="vr-btn leave" id="call-decline" title="Отклонить">${icon('phone-off', 22)}</button>
        <button class="vr-btn accept" id="call-accept" title="Принять">${icon('phone', 22)}</button>
      </div></div></div>`;
    document.getElementById('call-accept').onclick = acceptCall;
    document.getElementById('call-decline').onclick = declineCall;
    return;
  }

  let status;
  if (call.state === 'outgoing') status = 'Звоним…';
  else if (call.connected && call.start) {
    const s = Math.floor((Date.now() - call.start) / 1000);
    status = String(Math.floor(s / 60)).padStart(2, '0') + ':' + String(s % 60).padStart(2, '0');
  } else status = 'соединение…';

  const people = callPeople();
  const sharer = people.find(([uid, p]) => p.sharing && p.videoStream);
  let stage;
  if (sharer) {
    const [suid, sp] = sharer;
    const others = people.filter(([uid]) => uid !== suid);
    stage = `<div class="vr-stage"><div class="vr-main">${callTileHTML(suid, sp.name, sp.avatar, Object.assign({ big: true }, sp))}</div>
      <div class="vr-strip">${others.map(([uid, p]) => callTileHTML(uid, p.name, p.avatar, p)).join('')}</div></div>`;
  } else {
    stage = `<div class="vr-grid">${people.map(([uid, p]) => callTileHTML(uid, p.name, p.avatar, p)).join('')}</div>`;
  }
  const shareDisabled = !call.sharing && (call.remoteSharing || !shareSupported());
  // Кнопка звука демонстрации: у показывающего — отключить передачу звука,
  // у смотрящего — выключить звук локально (не влияя на показывающего).
  let audioBtn = '';
  if (call.sharing && call.shareHasAudio) {
    audioBtn = `<button class="vr-btn ${call.shareAudioMuted ? 'danger' : 'on'}" id="call-share-audio"
      title="${call.shareAudioMuted ? 'Включить звук демонстрации' : 'Выключить звук демонстрации (собеседник перестанет его слышать)'}">${icon(call.shareAudioMuted ? 'volume-x' : 'volume-2', 20)}</button>`;
  } else if (call.remoteSharing && call.remoteScreenAudio) {
    audioBtn = `<button class="vr-btn ${call.screenLocalMuted ? 'danger' : 'on'}" id="call-screen-audio"
      title="${call.screenLocalMuted ? 'Включить звук демонстрации' : 'Выключить звук демонстрации (только у вас)'}">${icon(call.screenLocalMuted ? 'volume-x' : 'volume-2', 20)}</button>`;
  }
  root.innerHTML = `<div class="vr-window">
    <div class="vr-top">
      <span class="vr-title">${icon('phone', 16)} ${name}</span>
      <span class="vr-count">${status}</span>
      <button class="icon-btn" id="call-min" title="Свернуть (звонок продолжится)">${icon('minimize', 18)}</button>
    </div>
    ${stage}
    <div class="vr-bar">
      <button class="vr-btn ${call.muted ? 'danger' : ''}" id="call-mute" title="${call.muted ? 'Включить микрофон' : 'Выключить микрофон'}">${icon(call.muted ? 'mic-off' : 'mic', 20)}</button>
      <button class="vr-btn ${call.sharing ? 'on' : ''}" id="call-share" ${shareDisabled ? 'disabled' : ''} title="Демонстрация экрана">${icon('monitor', 20)}</button>
      ${audioBtn}
      <button class="vr-btn leave" id="call-hangup" title="${call.state === 'outgoing' ? 'Отменить звонок' : 'Завершить звонок'}">${icon('phone-off', 20)}</button>
    </div></div>`;
  root.querySelectorAll('video.vr-video').forEach((v) => {
    const uid = Number(v.dataset.uid);
    const p = people.find(([id]) => id === uid);
    if (p && p[1].videoStream) { v.srcObject = p[1].videoStream; const pr = v.play(); if (pr && pr.catch) pr.catch(() => {}); }
  });
  document.getElementById('call-mute').onclick = toggleMute;
  document.getElementById('call-share').onclick = () => { call && call.sharing ? stopShare() : startShare(); };
  const sa = document.getElementById('call-share-audio'); if (sa) sa.onclick = toggleShareAudio;
  const sca = document.getElementById('call-screen-audio'); if (sca) sca.onclick = toggleScreenLocalAudio;
  document.getElementById('call-hangup').onclick = () => endCall(true);
  document.getElementById('call-min').onclick = () => { if (call) { call.minimized = true; renderCall(); } };
}

function renderCallMini() {
  let mini = document.getElementById('call-mini');
  if (!call || !call.minimized) { if (mini) mini.remove(); return; }
  if (!mini) { mini = document.createElement('div'); mini.id = 'call-mini'; document.body.appendChild(mini); }
  mini.innerHTML = `<span class="vm-title">${icon('phone', 15)} ${esc(call.peerName)}</span>
    <button class="icon-btn" id="cm-mute" title="${call.muted ? 'Включить микрофон' : 'Выключить микрофон'}">${icon(call.muted ? 'mic-off' : 'mic', 16)}</button>
    <button class="icon-btn" id="cm-expand" title="Развернуть">${icon('maximize', 16)}</button>
    <button class="icon-btn vm-leave" id="cm-leave" title="Завершить">${icon('phone-off', 16)}</button>`;
  mini.querySelector('#cm-mute').onclick = toggleMute;
  mini.querySelector('#cm-expand').onclick = () => { if (call) { call.minimized = false; renderCall(); } };
  mini.querySelector('#cm-leave').onclick = () => endCall(true);
}

// Демонстрация экрана теперь показывается прямо в окне звонка (большая плитка).
function renderScreen() {
  const sr = document.getElementById('screen-root');
  if (sr) sr.innerHTML = '';
  renderCall();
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
