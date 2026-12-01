/* Raut — голосовые комнаты (как голосовые каналы в Discord).
   Участники соединяются напрямую по WebRTC (полная сетка): звук и экран
   не проходят через сервер. Окно комнаты — плитки участников с аватарами
   и панель управления снизу, как в Discord. */
'use strict';

let VR = null;
// VR = {channelId, channelName, people: Map<uid, person>, peers: Map<uid, peer>,
//       local, muted, sharing, screen, minimized}
// person = {name, avatar, founder, muted, sharing, videoStream}
// peer   = {pc, audio, iceBuf, makingOffer}

function voiceSupported() {
  return typeof RTCPeerConnection !== 'undefined' &&
    !!(navigator.mediaDevices && navigator.mediaDevices.getUserMedia);
}

function vrSend(data) { wsSend({ type: 'voice', data }); }
function vsnd(n) { if (window.RautSound) window.RautSound.play(n); }

function voiceSecureHint() {
  const info = S.serverInfo || {};
  const port = info.https_port || (location.port ? Number(location.port) + 1 : 8331);
  return 'https://' + location.hostname + ':' + port;
}

/* ---------- Вход / выход ---------- */

async function joinVoice(channelId, channelName) {
  if (VR && VR.channelId === channelId) { setVoiceMinimized(false); return; }
  if (VR) { toast('Вы уже в другой голосовой комнате'); return; }
  if (window.RautCall && window.RautCall.active()) { toast('Сначала завершите текущий звонок'); return; }
  if (!voiceSupported()) { toast('Этот браузер не поддерживает голосовые комнаты', 'error'); return; }
  if (!window.isSecureContext) {
    toast('Для голоса откройте защищённый адрес: ' + voiceSecureHint(), 'error');
    return;
  }
  let local;
  try {
    local = await navigator.mediaDevices.getUserMedia({
      audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true }, video: false,
    });
  } catch (e) { toast('Нет доступа к микрофону: ' + e.message, 'error'); return; }
  VR = {
    channelId, channelName, people: new Map(), peers: new Map(),
    local, muted: false, sharing: false, screen: null, minimized: false,
    localMeter: meterStream(local, S.me.id),
  };
  // Себя — в список участников.
  VR.people.set(S.me.id, {
    name: S.me.username, avatar: S.me.avatar_url, founder: !!S.me.founder,
    muted: false, sharing: false, videoStream: null,
  });
  renderVoice();
  vrSend({ action: 'join', channel_id: channelId });
}

function leaveVoice() {
  if (!VR) return;
  vrSend({ action: 'leave', channel_id: VR.channelId });
  teardownVoice();
}

function teardownVoice() {
  if (!VR) return;
  vsnd('disconnect');
  if (VR.localMeter) VR.localMeter();
  VR.peers.forEach((p) => closePeer(p));
  if (VR.local) VR.local.getTracks().forEach((t) => t.stop());
  if (VR.screen) VR.screen.getTracks().forEach((t) => t.stop());
  VR = null;
  renderVoice();
  renderVoiceMini();
  if (typeof renderSidebar === 'function') renderSidebar();
}

/* ---------- WebRTC: полная сетка ---------- */

function makePeer(uid) {
  const person = VR.people.get(uid) || { name: '#' + uid };
  const pc = new RTCPeerConnection({ iceServers: [] });
  const peer = { pc, audio: null, iceBuf: [], makingOffer: false };
  VR.peers.set(uid, peer);
  if (VR.local) VR.local.getTracks().forEach((t) => pc.addTrack(t, VR.local));
  if (VR.sharing && VR.screen) VR.screen.getTracks().forEach((t) => pc.addTrack(t, VR.screen));
  pc.onicecandidate = (e) => {
    if (e.candidate && VR) {
      vrSend({ action: 'signal', channel_id: VR.channelId, to: uid, payload: { action: 'ice', candidate: e.candidate } });
    }
  };
  pc.ontrack = (e) => {
    if (!VR) return;
    const p = VR.people.get(uid);
    if (e.track.kind === 'video') {
      if (p) { p.videoStream = (e.streams && e.streams[0]) || new MediaStream([e.track]); p.sharing = true; }
      e.track.onended = () => { if (p) { p.sharing = false; p.videoStream = null; renderVoice(); } };
      renderVoice();
    } else {
      if (!peer.audio) {
        peer.audio = document.createElement('audio');
        peer.audio.autoplay = true;
        document.body.appendChild(peer.audio);
      }
      const stream = (e.streams && e.streams[0]) || new MediaStream([e.track]);
      peer.audio.srcObject = stream;
      const pr = peer.audio.play(); if (pr && pr.catch) pr.catch(() => {});
      if (peer.meter) peer.meter();
      peer.meter = meterStream(stream, uid);
    }
  };
  pc.onconnectionstatechange = () => {
    if (!VR) return;
    if (pc.connectionState === 'failed') { closePeer(peer); VR.peers.delete(uid); }
  };
  return peer;
}

function closePeer(peer) {
  if (!peer) return;
  if (peer.meter) { peer.meter(); peer.meter = null; }
  try { peer.pc.close(); } catch (e) {}
  if (peer.audio) { peer.audio.srcObject = null; peer.audio.remove(); }
}

async function offerTo(uid) {
  const peer = VR.peers.get(uid);
  if (!peer) return;
  try {
    const offer = await peer.pc.createOffer();
    await peer.pc.setLocalDescription(offer);
    vrSend({ action: 'signal', channel_id: VR.channelId, to: uid, payload: { action: 'offer', sdp: peer.pc.localDescription } });
  } catch (e) { /* соединение не удалось — участник останется без звука */ }
}

async function handleSignal(from, payload) {
  if (!VR || !payload) return;
  let peer = VR.peers.get(from);
  if (!peer) peer = makePeer(from);
  const act = payload.action;
  try {
    if (act === 'offer') {
      await peer.pc.setRemoteDescription(payload.sdp);
      flushPeerIce(peer);
      const answer = await peer.pc.createAnswer();
      await peer.pc.setLocalDescription(answer);
      vrSend({ action: 'signal', channel_id: VR.channelId, to: from, payload: { action: 'answer', sdp: peer.pc.localDescription } });
    } else if (act === 'answer') {
      await peer.pc.setRemoteDescription(payload.sdp);
      flushPeerIce(peer);
    } else if (act === 'ice') {
      if (peer.pc.remoteDescription) { try { await peer.pc.addIceCandidate(payload.candidate); } catch (e) {} }
      else peer.iceBuf.push(payload.candidate);
    }
  } catch (e) { /* игнорируем сбой одного соединения */ }
}

function flushPeerIce(peer) {
  peer.iceBuf.forEach((c) => peer.pc.addIceCandidate(c).catch(() => {}));
  peer.iceBuf = [];
}

/* ---------- Микрофон / демонстрация ---------- */

function toggleVoiceMute() {
  if (!VR || !VR.local) return;
  VR.muted = !VR.muted;
  VR.local.getAudioTracks().forEach((t) => { t.enabled = !VR.muted; });
  const me = VR.people.get(S.me.id); if (me) me.muted = VR.muted;
  vrSend({ action: 'mute', channel_id: VR.channelId, muted: VR.muted });
  vsnd(VR.muted ? 'mute' : 'unmute');
  renderVoice(); renderVoiceMini();
}

async function toggleVoiceShare() {
  if (!VR) return;
  if (VR.sharing) { stopVoiceShare(); return; }
  // Одновременно показывает экран только один участник.
  for (const [uid, p] of VR.people) { if (uid !== S.me.id && p.sharing) { toast('Другой участник уже показывает экран'); return; } }
  if (!(navigator.mediaDevices && navigator.mediaDevices.getDisplayMedia)) {
    toast('Браузер не поддерживает демонстрацию экрана', 'error'); return;
  }
  let stream;
  try { stream = await navigator.mediaDevices.getDisplayMedia({ video: { frameRate: 30 }, audio: false }); }
  catch (e) { if (e && e.name !== 'NotAllowedError') toast('Не удалось начать показ: ' + e.message, 'error'); return; }
  if (!VR) { stream.getTracks().forEach((t) => t.stop()); return; }
  const track = stream.getVideoTracks()[0];
  if (!track) { stream.getTracks().forEach((t) => t.stop()); return; }
  VR.screen = stream; VR.sharing = true;
  vsnd('share');
  track.onended = () => stopVoiceShare();
  const me = VR.people.get(S.me.id); if (me) { me.sharing = true; me.videoStream = stream; }
  vrSend({ action: 'share', channel_id: VR.channelId, on: true });
  // Добавляем видеодорожку всем собеседникам и пересогласовываем.
  VR.peers.forEach((peer, uid) => {
    try { peer.pc.addTrack(track, stream); offerTo(uid); } catch (e) {}
  });
  renderVoice();
}

function stopVoiceShare() {
  if (!VR || !VR.sharing) return;
  VR.sharing = false;
  const me = VR.people.get(S.me.id); if (me) { me.sharing = false; me.videoStream = null; }
  if (VR.screen) { VR.screen.getTracks().forEach((t) => t.stop()); VR.screen = null; }
  vrSend({ action: 'share', channel_id: VR.channelId, on: false });
  VR.peers.forEach((peer, uid) => {
    const sender = peer.pc.getSenders && peer.pc.getSenders().find((s) => s.track && s.track.kind === 'video');
    if (sender) { try { peer.pc.removeTrack(sender); offerTo(uid); } catch (e) {} }
  });
  renderVoice();
}

/* ---------- События от сервера ---------- */

function handleVoiceEvent(d) {
  const act = d.action;
  if (act === 'error') { toast(d.message || 'Ошибка голосовой комнаты', 'error'); if (VR && !VR.peers.size) teardownVoice(); return; }
  if (!VR) return;
  if (act === 'closed' && d.channel_id === VR.channelId) {
    toast('Голосовая комната закрыта'); teardownVoice(); return;
  }
  if (d.channel_id !== VR.channelId) return;
  switch (act) {
    case 'state': {
      // Я — новичок: запоминаю состав и жду офферов от остальных.
      d.participants.forEach((p) => {
        VR.people.set(p.user_id, {
          name: p.username, avatar: p.avatar_url, founder: !!p.founder,
          muted: !!p.muted, sharing: !!p.sharing, videoStream: null,
        });
        if (p.user_id !== S.me.id && !VR.peers.has(p.user_id)) makePeer(p.user_id);
      });
      renderVoice();
      vsnd('connect'); // мы вошли в комнату
      break;
    }
    case 'peer_joined': {
      const u = d.user;
      VR.people.set(u.user_id, {
        name: u.username, avatar: u.avatar_url, founder: !!u.founder,
        muted: !!u.muted, sharing: !!u.sharing, videoStream: null,
      });
      if (u.user_id !== S.me.id) { makePeer(u.user_id); offerTo(u.user_id); vsnd('join'); }
      renderVoice();
      break;
    }
    case 'peer_left': {
      const peer = VR.peers.get(d.user_id);
      if (peer) { closePeer(peer); VR.peers.delete(d.user_id); }
      VR.people.delete(d.user_id);
      renderVoice();
      vsnd('leave');
      break;
    }
    case 'mute': {
      const p = VR.people.get(d.from); if (p) p.muted = !!d.muted;
      renderVoice();
      break;
    }
    case 'share': {
      const p = VR.people.get(d.from);
      if (p) { p.sharing = !!d.on; if (!d.on) p.videoStream = null; }
      renderVoice();
      break;
    }
    case 'signal':
      handleSignal(d.from, d.payload);
      break;
  }
}

/* ---------- Окно комнаты (как в Discord) ---------- */

function setVoiceMinimized(v) {
  if (!VR) return;
  VR.minimized = v;
  renderVoice(); renderVoiceMini();
}

function voiceTileHTML(uid, p, big) {
  const isMe = uid === S.me.id;
  const ava = p.videoStream
    ? ''
    : (p.avatar ? `<img class="vr-ava" src="${esc(p.avatar)}" alt="">`
       : `<div class="vr-ava vr-ava-letter" style="background:${colorFor(uid)}">${esc(initials(p.name))}</div>`);
  const video = p.videoStream ? `<video class="vr-video" data-uid="${uid}" autoplay playsinline ${isMe ? 'muted' : ''}></video>` : '';
  return `<div class="vr-tile ${big ? 'big' : ''} ${p.sharing ? 'sharing' : ''}" data-uid="${uid}" data-muted="${p.muted ? 1 : 0}">
    ${video}${ava}
    <div class="vr-name">${p.muted ? icon('mic-off', 13) : icon('mic', 13)} ${esc(p.name)}${isMe ? ' (вы)' : ''}${p.founder ? ' ' + icon('shield', 12) : ''}</div>
  </div>`;
}

function renderVoice() {
  const root = document.getElementById('voice-root');
  if (!root) return;
  if (!VR || VR.minimized) { root.innerHTML = ''; root.classList.add('hidden'); return; }
  root.classList.remove('hidden');
  const people = [...VR.people.entries()];
  const sharer = people.find(([uid, p]) => p.sharing && p.videoStream);
  let stage;
  if (sharer) {
    const [suid, sp] = sharer;
    const others = people.filter(([uid]) => uid !== suid);
    stage = `<div class="vr-stage">
      <div class="vr-main">${voiceTileHTML(suid, sp, true)}</div>
      <div class="vr-strip">${others.map(([uid, p]) => voiceTileHTML(uid, p, false)).join('')}</div>
    </div>`;
  } else {
    stage = `<div class="vr-grid ${people.length === 1 ? 'solo' : ''}">${people.map(([uid, p]) => voiceTileHTML(uid, p, false)).join('')}</div>`;
  }
  const shareDisabled = !VR.sharing && people.some(([uid, p]) => uid !== S.me.id && p.sharing);
  root.innerHTML = `
    <div class="vr-window">
      <div class="vr-top">
        <span class="vr-title">${icon('volume-2', 16)} ${esc(VR.channelName)}</span>
        <span class="vr-count">${icon('users', 14)} ${people.length}</span>
        <button class="icon-btn" id="vr-min" title="Свернуть (голос продолжится)">${icon('minimize', 18)}</button>
      </div>
      ${stage}
      <div class="vr-bar">
        <button class="vr-btn ${VR.muted ? 'danger' : ''}" id="vr-mute" title="${VR.muted ? 'Включить микрофон' : 'Выключить микрофон'}">${icon(VR.muted ? 'mic-off' : 'mic', 20)}</button>
        <button class="vr-btn ${VR.sharing ? 'on' : ''}" id="vr-share" ${shareDisabled ? 'disabled' : ''} title="Демонстрация экрана">${icon('monitor', 20)}</button>
        <button class="vr-btn leave" id="vr-leave" title="Выйти из комнаты">${icon('phone-off', 20)}</button>
      </div>
    </div>`;
  // Привязываем видеопотоки к элементам.
  root.querySelectorAll('video.vr-video').forEach((v) => {
    const p = VR.people.get(Number(v.dataset.uid));
    if (p && p.videoStream) { v.srcObject = p.videoStream; const pr = v.play(); if (pr && pr.catch) pr.catch(() => {}); }
  });
  root.querySelector('#vr-mute').onclick = toggleVoiceMute;
  root.querySelector('#vr-share').onclick = toggleVoiceShare;
  root.querySelector('#vr-leave').onclick = leaveVoice;
  root.querySelector('#vr-min').onclick = () => setVoiceMinimized(true);
}

function renderVoiceMini() {
  let mini = document.getElementById('voice-mini');
  if (!VR || !VR.minimized) { if (mini) mini.remove(); return; }
  if (!mini) {
    mini = document.createElement('div');
    mini.id = 'voice-mini';
    document.body.appendChild(mini);
  }
  mini.innerHTML = `
    <span class="vm-title">${icon('volume-2', 15)} ${esc(VR.channelName)}</span>
    <button class="icon-btn" id="vm-mute" title="${VR.muted ? 'Включить микрофон' : 'Выключить микрофон'}">${icon(VR.muted ? 'mic-off' : 'mic', 16)}</button>
    <button class="icon-btn" id="vm-expand" title="Развернуть">${icon('maximize', 16)}</button>
    <button class="icon-btn vm-leave" id="vm-leave" title="Выйти">${icon('phone-off', 16)}</button>`;
  mini.querySelector('#vm-mute').onclick = toggleVoiceMute;
  mini.querySelector('#vm-expand').onclick = () => setVoiceMinimized(false);
  mini.querySelector('#vm-leave').onclick = leaveVoice;
}

/* Доступ из app.js. */
window.RautVoice = {
  join: joinVoice,
  leave: leaveVoice,
  handleEvent: handleVoiceEvent,
  active: () => !!VR,
  channelId: () => (VR ? VR.channelId : null),
  refresh: () => { renderVoice(); renderVoiceMini(); },
};
