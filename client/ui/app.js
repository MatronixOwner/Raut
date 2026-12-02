/* Raut — интерфейс чата. Весь UI на русском, без внешних зависимостей. */
'use strict';

/* ---------- Утилиты ---------- */

const $ = (sel) => document.querySelector(sel);

function esc(s) {
  return String(s ?? '').replace(/[&<>"']/g, (c) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  }[c]));
}

function el(html) {
  const t = document.createElement('template');
  t.innerHTML = html.trim();
  return t.content.firstElementChild;
}

/* Приглушённая «салонная» палитра аватаров — под карминовую тему. */
const AV_COLORS = ['#b0483a', '#c2913c', '#7d9c6b', '#5f8a8b', '#9c6b9e', '#c07a4e', '#8f9e4f', '#b05a7a'];

function colorFor(id) { return AV_COLORS[Math.abs(Number(id) || 0) % AV_COLORS.length]; }

function initials(name) {
  const parts = String(name || '?').trim().split(/[\s_.-]+/).filter(Boolean);
  if (parts.length >= 2) return (parts[0][0] + parts[1][0]).toUpperCase();
  return String(name || '?').slice(0, 2).toUpperCase();
}

function avatarHTML(user, size) {
  const cls = 'avatar a' + size;
  if (user && user.avatar_url) {
    return `<img class="${cls}" src="${esc(user.avatar_url)}" alt="">`;
  }
  const bg = colorFor(user ? user.id : 0);
  return `<div class="${cls}" style="background:${bg}">${esc(initials(user ? user.username : '?'))}</div>`;
}

// Постоянный бейдж создателя Raut (ник MertBers).
function founderBadge(u) {
  return u && u.founder ? `<span class="founder-badge" title="Создатель Raut">${icon('shield', 11)} Owner Raut</span>` : '';
}

// Баннер карточки профиля: картинка либо акцентный цвет.
function bannerStyle(u) {
  if (u && u.banner_url) return `background-image:url('${esc(u.banner_url)}')`;
  const a = (u && u.accent) || '';
  if (a) return `background:linear-gradient(120deg, ${esc(a)}, var(--surface-2))`;
  return '';
}

function fmtTime(ms) {
  const d = new Date(ms);
  const now = new Date();
  const hm = d.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' });
  const day = new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const diff = Math.round((today - day) / 86400000);
  if (diff === 0) return 'сегодня в ' + hm;
  if (diff === 1) return 'вчера в ' + hm;
  return d.toLocaleDateString('ru-RU') + ', ' + hm;
}

function fmtDate(ms) {
  return new Date(ms).toLocaleDateString('ru-RU', { day: 'numeric', month: 'long', year: 'numeric' });
}

function fmtDateTime(ms) {
  return new Date(ms).toLocaleString('ru-RU', {
    day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit',
  });
}

function hasPerm(bit) {
  const p = S.detail ? S.detail.my_permissions : 0;
  return (p & PERMS.ADMIN) !== 0 || (p & bit) !== 0;
}

function myMember() {
  if (!S.detail || !S.me) return null;
  return S.detail.members.find((m) => m.user.id === S.me.id) || null;
}

function memberById(uid) {
  if (!S.detail) return null;
  return S.detail.members.find((m) => m.user.id === uid) || null;
}

function memberPerms(member) {
  if (!S.detail) return 0;
  if (S.detail.guild.owner_id === member.user.id) return 511;
  let p = 0;
  for (const r of S.detail.roles) {
    if (r.is_default || member.role_ids.includes(r.id)) p |= r.permissions;
  }
  return p;
}

function roleColorFor(uid) {
  const m = memberById(uid);
  if (m && S.detail) {
    for (const rid of m.role_ids) {
      const r = S.detail.roles.find((x) => x.id === rid);
      if (r && r.color) return r.color;
    }
  }
  return colorFor(uid);
}

function canModerate(uid) {
  if (!S.detail || !S.me) return false;
  if (uid === S.me.id) return false;
  if (uid === S.detail.guild.owner_id) return false;
  const m = memberById(uid);
  if (!m) return false;
  const iAmOwner = S.detail.guild.owner_id === S.me.id;
  if (!iAmOwner && (memberPerms(m) & PERMS.ADMIN)) return false;
  return true;
}

function cacheUser(u) { if (u && u.id) S.users.set(u.id, u); }

function userById(uid) {
  const m = memberById(uid);
  if (m) return m.user;
  return S.users.get(uid) || { id: uid, username: 'Неизвестный', avatar_url: '' };
}

/* ---------- Тосты и модальные окна ---------- */

function toast(msg, type) {
  const t = el(`<div class="toast ${type || ''}">${esc(msg)}</div>`);
  $('#toast-root').appendChild(t);
  setTimeout(() => t.remove(), 4200);
}

function closeModal() { $('#modal-root').innerHTML = ''; }

function openModal(title, bodyHTML, opts = {}) {
  closeModal();
  const overlay = el(`
    <div class="modal-overlay">
      <div class="modal ${opts.wide ? 'wide' : ''}">
        <div class="modal-head"><h3>${esc(title)}</h3><button class="modal-x" title="Закрыть">${icon('x', 16)}</button></div>
        <div class="modal-body">${bodyHTML}</div>
      </div>
    </div>`);
  $('#modal-root').appendChild(overlay);
  overlay.addEventListener('mousedown', (e) => { if (e.target === overlay) closeModal(); });
  overlay.querySelector('.modal-x').onclick = closeModal;
  if (opts.onMount) opts.onMount(overlay);
  const first = overlay.querySelector('input, textarea, button.btn');
  if (first) setTimeout(() => first.focus(), 30);
  return overlay;
}

function confirmModal(title, text, onYes, opts = {}) {
  openModal(title, `
    <p class="modal-text">${esc(text)}</p>
    ${opts.extraHTML || ''}
    <div class="modal-actions">
      <button class="btn secondary" data-x="no">Отмена</button>
      <button class="btn ${opts.danger === false ? '' : 'danger'}" data-x="yes">${esc(opts.yesLabel || 'Подтвердить')}</button>
    </div>`, {
    onMount(ov) {
      ov.querySelector('[data-x=no]').onclick = closeModal;
      ov.querySelector('[data-x=yes]').onclick = async () => {
        try { await onYes(ov); } catch (e) { toast(e.message, 'error'); }
      };
    },
  });
}

/* ---------- Авторизация ---------- */

function renderAuth(mode) {
  $('#main-view').classList.add('hidden');
  const v = $('#auth-view');
  v.classList.remove('hidden');
  const reg = mode === 'register';
  v.innerHTML = `
    <div class="auth-card">
      <div class="auth-logo"><img class="auth-icon" src="/icon.png" alt=""><h1>Raut</h1></div>
      <p class="auth-sub">Чат для своих. Работает локально, без интернета —
      данные остаются на вашем компьютере.</p>
      <div class="auth-tabs">
        <button data-tab="login" class="${reg ? '' : 'active'}">Вход</button>
        <button data-tab="register" class="${reg ? 'active' : ''}">Регистрация</button>
      </div>
      <form id="auth-form">
        <div class="field">
          <label>Ник</label>
          <input type="text" id="a-user" autocomplete="username" maxlength="32" placeholder="например, Иван" required>
          ${reg ? '<div class="hint">От 3 до 32 символов: буквы, цифры, знаки _ . -</div>' : ''}
        </div>
        <div class="field">
          <label>Пароль</label>
          <input type="password" id="a-pass" autocomplete="${reg ? 'new-password' : 'current-password'}" maxlength="128" placeholder="Минимум 8 символов" required>
        </div>
        ${reg ? `
        <div class="field">
          <label>Повторите пароль</label>
          <input type="password" id="a-pass2" autocomplete="new-password" maxlength="128" required>
        </div>
        <label class="consent-row">
          <input type="checkbox" id="a-consent">
          <span>Я даю <a href="#" id="a-privacy">согласие на обработку персональных данных</a>
          в соответствии с политикой (152-ФЗ). Мы храним минимум данных: ник, пароль в виде хеша и аватар.</span>
        </label>` : ''}
        <button class="btn block" type="submit">${reg ? 'Создать аккаунт' : 'Войти'}</button>
      </form>
    </div>`;
  v.querySelectorAll('.auth-tabs button').forEach((b) => {
    b.onclick = () => renderAuth(b.dataset.tab);
  });
  const priv = v.querySelector('#a-privacy');
  if (priv) priv.onclick = async (e) => {
    e.preventDefault();
    try {
      const res = await fetch('/privacy.html');
      const html = await res.text();
      openModal('Политика обработки персональных данных', `<div class="privacy-doc">${html}</div>`, { wide: true });
    } catch (err) { toast('Не удалось загрузить политику', 'error'); }
  };
  v.querySelector('#auth-form').onsubmit = async (e) => {
    e.preventDefault();
    const username = $('#a-user').value.trim();
    const password = $('#a-pass').value;
    try {
      if (reg) {
        if (password !== $('#a-pass2').value) throw new ApiError('Пароли не совпадают');
        if (!$('#a-consent').checked) throw new ApiError('Нужно согласие на обработку персональных данных');
        const data = await api('POST', '/api/auth/register', { username, password, consent: true });
        localStorage.setItem('raut_token', data.token);
        S.token = data.token;
        toast('Добро пожаловать в Raut, ' + data.user.username + '!', 'ok');
      } else {
        const data = await api('POST', '/api/auth/login', { username, password });
        localStorage.setItem('raut_token', data.token);
        S.token = data.token;
      }
      await boot();
    } catch (err) { toast(err.message, 'error'); }
  };
}

/* ---------- Запуск ---------- */

async function boot() {
  parseInviteHash();
  if (!S.token) { renderAuth('login'); return; }
  try {
    S.me = await api('GET', '/api/me');
  } catch (e) {
    if (e.status === 401) { renderAuth('login'); return; }
    renderAuth('login');
    toast(e.message, 'error');
    return;
  }
  $('#auth-view').classList.add('hidden');
  $('#main-view').classList.remove('hidden');
  renderRail();
  renderSidebar();
  renderEmptyChat();
  renderUserPanel();
  wsConnect();
}

function parseInviteHash() {
  const m = location.hash.match(/invite=([A-Za-z0-9]+)/);
  if (m) {
    S.pendingInvite = m[1];
    history.replaceState(null, '', location.pathname);
  }
}

/* ---------- Рендер: серверы (вкладки в верхней панели) ---------- */

function renderRail() {
  const rail = $('#guild-rail');
  const dmUnread = S.dms.some((d) => S.unreadGuilds.has(d.id));
  let html = `<button class="guild-tab home ${S.dmMode ? 'active' : ''}" data-action="dm-home" title="Личные сообщения">
    ${icon('message-circle', 16)}<span class="g-label">Личные</span>${dmUnread ? '<span class="dot"></span>' : ''}</button>`;
  for (const g of S.guilds.filter((x) => x.kind !== 'dm')) {
    html += `<button class="guild-tab ${!S.dmMode && g.id === S.guildId ? 'active' : ''}" data-guild="${g.id}" title="${esc(g.name)}">
      <span class="g-tile">${esc(initials(g.name))}</span>
      <span class="g-label">${esc(g.name)}</span>
      ${S.unreadGuilds.has(g.id) ? '<span class="dot"></span>' : ''}
    </button>`;
  }
  html += '<button class="guild-tab action" data-action="new-guild" title="Создать сервер">' + icon('plus', 15) + ' сервер</button>';
  html += '<button class="guild-tab action" data-action="join-guild" title="Присоединиться по приглашению">' + icon('arrow-right', 15) + ' по приглашению</button>';
  rail.innerHTML = html;
}

/* ---------- Личные сообщения (DM) ---------- */

async function loadDMs() {
  try { S.dms = await api('GET', '/api/dm'); } catch (e) { S.dms = []; }
}

async function openDMHome() {
  S.dmMode = true;
  S.guildId = null; S.detail = null; S.channelId = null; S.messages = [];
  await loadDMs();
  renderRail(); renderSidebar(); renderUserPanel();
  if (S.dms.length) { await selectDM(S.dms[0].id); }
  else renderEmptyChat();
}

async function selectDM(id) {
  S.dmMode = true;
  if (S.guildId === id && S.detail) { renderSidebar(); return; }
  S.guildId = id; S.channelId = null; S.messages = [];
  S.unreadGuilds.delete(id);
  S.detail = null;
  renderRail();
  await loadGuild();
}

function renderDMSidebar() {
  const header = $('#guild-header');
  const list = $('#channel-list');
  header.innerHTML = `<span class="g-name">Личные сообщения</span>
    <div class="g-actions"><button class="icon-btn" data-action="add-friend" title="Добавить друга по нику">${icon('user-plus', 15)} друг</button></div>`;
  let html = '<div class="ch-section"><span>Диалоги</span></div>';
  if (!S.dms.length) html += '<div class="ch-empty">Пока нет диалогов.<br>Нажмите «друг», чтобы добавить собеседника по нику.</div>';
  for (const d of S.dms) {
    const p = d.partner;
    html += `<div class="channel dm ${d.id === S.guildId ? 'active' : ''}" data-dm="${d.id}" title="Открыть диалог">
      <span class="dm-ava">${avatarHTML(p, 28)}${d.online ? '<span class="online-dot"></span>' : ''}</span>
      <span class="ch-name">${esc(p.username)} ${founderBadge(p)}</span>
      ${S.unreadGuilds.has(d.id) ? '<span class="unread-dot"></span>' : ''}
    </div>`;
  }
  list.innerHTML = html;
}

function addFriendModal() {
  openModal('Добавить друга', `
    <p class="modal-text">Введите ник друга — откроется личный диалог. В нём можно переписываться и звонить напрямую, вне серверов.</p>
    <div class="field" style="margin-top:12px"><label>Ник друга</label>
      <input type="text" id="f-name" maxlength="32" placeholder="Например, MertBers"></div>
    <div class="modal-actions">
      <button class="btn secondary" data-x="cancel">Отмена</button>
      <button class="btn" data-x="ok">${icon('message-circle', 15)} Открыть диалог</button>
    </div>`, {
    onMount(ov) {
      ov.querySelector('[data-x=cancel]').onclick = closeModal;
      const submit = async () => {
        const name = ov.querySelector('#f-name').value.trim();
        if (!name) { toast('Введите ник друга', 'error'); return; }
        try {
          const res = await api('POST', '/api/dm', { username: name });
          closeModal();
          await loadDMs();
          await selectDM(res.guild.id);
          toast('Диалог открыт', 'ok');
        } catch (e) { toast(e.message, 'error'); }
      };
      ov.querySelector('[data-x=ok]').onclick = submit;
      ov.querySelector('#f-name').addEventListener('keydown', (e) => { if (e.key === 'Enter') submit(); });
    },
  });
}

/* ---------- Рендер: сайдбар ---------- */

function renderSidebar() {
  const header = $('#guild-header');
  const list = $('#channel-list');
  if (S.dmMode) { renderDMSidebar(); return; }
  if (!S.detail) {
    header.innerHTML = '<span class="g-name" style="color:var(--muted)">Raut</span>';
    list.innerHTML = '';
    return;
  }
  const g = S.detail.guild;
  const canManage = hasPerm(PERMS.MANAGE_CHANNELS);
  const canSettings = S.detail.guild.owner_id === S.me.id || hasPerm(PERMS.ADMIN) ||
    hasPerm(PERMS.MANAGE_ROLES) || hasPerm(PERMS.MANAGE_CHANNELS) || hasPerm(PERMS.BAN);
  header.innerHTML = `
    <span class="g-name" title="${esc(g.name)}">${esc(g.name)}</span>
    <div class="g-actions">
      <button class="icon-btn" data-action="invite" title="Пригласить на сервер">${icon('link', 15)} пригласить</button>
      ${canSettings ? '<button class="icon-btn" data-action="settings" title="Настройки сервера">' + icon('settings', 15) + ' настройки</button>' : ''}
    </div>`;
  const textChs = S.detail.channels.filter((c) => c.kind !== 'voice');
  const voiceChs = S.detail.channels.filter((c) => c.kind === 'voice');
  const myVoice = window.RautVoice ? window.RautVoice.channelId() : null;
  let html = `<div class="ch-section"><span>Текстовые каналы</span>
    ${canManage ? '<button data-action="new-channel" title="Создать канал">' + icon('plus', 15) + '</button>' : ''}</div>`;
  for (const c of textChs) {
    html += `
      <div class="channel ${c.id === S.channelId ? 'active' : ''}" data-channel="${c.id}">
        <span class="hash">${icon('hash', 16)}</span>
        <span class="ch-name">${esc(c.name)}</span>
        ${S.unreadChannels.has(c.id) ? '<span class="unread-dot"></span>' : ''}
        ${canManage ? `<button class="ch-edit" data-edit-channel="${c.id}" title="Переименовать канал">${icon('edit', 14)}</button>` : ''}
      </div>`;
  }
  html += `<div class="ch-section"><span>Голосовые комнаты</span>
    ${canManage ? '<button data-action="new-voice" title="Создать голосовую комнату">' + icon('plus', 15) + '</button>' : ''}</div>`;
  if (!voiceChs.length) {
    html += '<div class="ch-empty">Пока нет голосовых комнат</div>';
  }
  for (const c of voiceChs) {
    const inThis = myVoice === c.id;
    const people = S.voice[c.id] || [];
    html += `
      <div class="channel voice ${inThis ? 'active' : ''}" data-voice="${c.id}" title="Нажмите, чтобы войти в голосовую комнату">
        <span class="hash">${icon('volume-2', 16)}</span>
        <span class="ch-name">${esc(c.name)}</span>
        ${people.length ? `<span class="vc-count">${people.length}</span>` : ''}
        ${canManage ? `<button class="ch-edit" data-edit-channel="${c.id}" title="Переименовать комнату">${icon('edit', 14)}</button>` : ''}
      </div>`;
    for (const p of people) {
      html += `<div class="vc-member">${avatarHTML({ id: p.user_id, username: p.username, avatar_url: p.avatar_url }, 28)}
        <span class="vc-name">${esc(p.username)}</span>
        ${p.muted ? icon('mic-off', 13) : ''}${p.sharing ? icon('monitor', 13) : ''}</div>`;
    }
  }
  list.innerHTML = html;
}

function renderUserPanel() {
  const p = $('#user-panel');
  if (!S.me) { p.innerHTML = ''; return; }
  p.innerHTML = `
    ${avatarHTML(S.me, 32)}
    <div class="u-info" data-action="profile" title="Открыть профиль">
      <div class="u-name">${esc(S.me.username)} ${founderBadge(S.me)}</div>
      <div class="u-status">${S.me.status ? esc(S.me.status) : 'в сети'}</div>
    </div>
    <button class="icon-btn" data-action="toggle-sound" title="${soundOn() ? 'Звуки включены — нажмите, чтобы выключить' : 'Звуки выключены — нажмите, чтобы включить'}">${icon(soundOn() ? 'volume-2' : 'volume-x', 16)}</button>
    <button class="icon-btn" data-action="profile" title="Профиль и настройки">${icon('settings', 16)}</button>`;
}

function soundOn() { return !!(window.RautSound && window.RautSound.enabled); }
function snd(name) { if (window.RautSound) window.RautSound.play(name); }

// Зелёная подсветка плитки говорящего (используется в звонках и комнатах).
function setSpeaking(uid, on) {
  document.querySelectorAll('.vr-tile[data-uid="' + uid + '"]').forEach((t) => t.classList.toggle('speaking', !!on));
}
function meterStream(stream, uid) {
  return window.RautSound ? window.RautSound.meter(stream, (on) => setSpeaking(uid, on)) : () => {};
}

/* ---------- Демонстрация экрана: 1080p при 60 к/с ---------- */

// Захват экрана: просим Full HD 60 к/с. «ideal» — браузер выдаёт ближайшее,
// что реально даёт система (если монитор/окно меньше — не ломает захват).
const SCREEN_MAX_BITRATE = 15 * 1000 * 1000; // 15 Мбит/с — потолок для 1080p60 в локальной сети
function screenCaptureConstraints() {
  return {
    video: { width: { ideal: 1920 }, height: { ideal: 1080 }, frameRate: { ideal: 60 } },
    audio: true,
  };
}
// Помечаем видеодорожку: со звуком это обычно ролик/игра (важна плавность),
// без звука — рабочий стол/текст (важна чёткость).
function hintScreenTrack(stream) {
  const vt = stream.getVideoTracks()[0];
  if (vt) { try { vt.contentHint = stream.getAudioTracks().length ? 'motion' : 'detail'; } catch (e) {} }
}
// Настройка кодировщика: высокий битрейт, без уменьшения разрешения, до 60 к/с.
// Без этого WebRTC занижает качество экранного потока (мылит и режет кадры).
async function tuneScreenSender(sender) {
  if (!sender || !sender.track || sender.track.kind !== 'video' || !sender.getParameters) return;
  try {
    const p = sender.getParameters();
    if (!p.encodings || !p.encodings.length) p.encodings = [{}];
    p.encodings[0].maxBitrate = SCREEN_MAX_BITRATE;
    p.encodings[0].maxFramerate = 60;
    p.encodings[0].scaleResolutionDownBy = 1;      // не уменьшать ниже 1080p
    p.degradationPreference = 'maintain-resolution'; // при нехватке ресурсов держать 1080p
    await sender.setParameters(p);
  } catch (e) { /* не все браузеры поддерживают setParameters — не критично */ }
}
function tuneScreenSenders(senders) {
  return Promise.all((senders || []).map((s) => tuneScreenSender(s)));
}

/* ---------- Рендер: чат ---------- */

function activeChannel() {
  if (!S.detail) return null;
  return S.detail.channels.find((c) => c.id === S.channelId) || null;
}

function renderChatHeader() {
  const h = $('#chat-header');
  const c = activeChannel();
  if (!c) { h.innerHTML = ''; return; }
  if (S.detail && S.detail.guild.kind === 'dm') {
    const m = S.detail.members.find((x) => x.user.id !== S.me.id);
    const pu = m ? m.user : { username: 'Диалог' };
    h.innerHTML = `<span class="hash">${icon('at-sign', 18)}</span><span class="chat-title">${esc(pu.username)}</span>
      <span class="chat-sub">личные сообщения${m && m.online ? ' · в сети' : ''}</span>
      <span class="spacer"></span>
      <button class="btn small" id="dm-call" ${m && m.online ? '' : 'disabled title="Собеседник не в сети"'}>${icon('phone', 15)} Позвонить</button>`;
    const cb = h.querySelector('#dm-call');
    if (cb && m) cb.onclick = () => { if (window.RautCall) window.RautCall.start(m.user.id); };
    return;
  }
  const canManage = hasPerm(PERMS.MANAGE_CHANNELS);
  const n = S.detail ? S.detail.members.length : 0;
  h.innerHTML = `<span class="hash">${icon('hash', 18)}</span><span class="chat-title">${esc(c.name)}</span>
    <span class="chat-sub">канал сервера «${esc(S.detail.guild.name)}»</span>
    <span class="spacer"></span>
    <button class="members-toggle ${S.membersOpen ? 'on' : ''}" data-action="toggle-members" title="Показать или скрыть участников">${icon('users', 16)} Участники · ${n}</button>
    ${canManage ? `<button class="icon-btn" data-action="rename-channel" title="Переименовать канал">${icon('edit', 16)}</button>
    <button class="icon-btn" data-action="delete-channel" title="Удалить канал">${icon('trash', 16)}</button>` : ''}`;
}

function renderEmptyChat() {
  $('#chat-header').innerHTML = '';
  $('#composer-wrap').innerHTML = '';
  $('#typing').textContent = '';
  S.membersOpen = false;
  const mem = $('#members');
  mem.innerHTML = '';
  mem.classList.add('hidden');
  const box = $('#messages');
  if (S.guilds.length === 0) {
    box.innerHTML = `
      <div class="empty-state">
        <div class="big">${icon('message', 44)}</div>
        <h2>Добро пожаловать в Raut</h2>
        <p>Создайте свой сервер или примите приглашение.<br>
        Всё работает локально: данные не покидают ваш компьютер.</p>
        <div style="display:flex;gap:10px">
          <button class="btn" data-action="new-guild">${icon('plus', 16)} Создать сервер</button>
          <button class="btn secondary" data-action="join-guild">${icon('arrow-right', 16)} Ввести приглашение</button>
        </div>
      </div>`;
  } else {
    box.innerHTML = `<div class="empty-state"><div class="big">${icon('hash', 44)}</div><h2>Выберите канал</h2><p>Слева — список каналов вашего сервера.</p></div>`;
  }
}

function messageHTML(m) {
  if (m.kind === 'system') {
    return `<div class="msg-system" data-id="${m.id}">${esc(m.author.username)} ${esc(m.content)} <span class="sys-time">· ${fmtTime(m.created_at)}</span></div>`;
  }
  const canDel = (S.me && m.author.id === S.me.id) || hasPerm(PERMS.MANAGE_MESSAGES);
  const mine = !!(S.me && m.author.id === S.me.id);
  const color = roleColorFor(m.author.id);
  return `
    <div class="msg ${mine ? 'mine' : ''}" data-id="${m.id}">
      ${avatarHTML(m.author, 36)}
      <div class="msg-body">
        <div class="msg-head">
          <span class="msg-author" style="color:${esc(color)}" data-user="${m.author.id}">${mine ? 'Вы' : esc(m.author.username)}</span>
          ${founderBadge(m.author)}
          <span class="msg-time">${fmtTime(m.created_at)}</span>
        </div>
        ${m.content ? '<div class="msg-text">' + esc(m.content) + '</div>' : ''}
        ${fileHTML(m.file)}
      </div>
      ${canDel ? '<button class="msg-del" title="Удалить сообщение">' + icon('trash', 14) + '</button>' : ''}
    </div>`;
}

function renderMessages() {
  const box = $('#messages');
  if (!activeChannel()) { renderEmptyChat(); return; }
  const prevTop = box.scrollTop;
  let html = '';
  if (S.hasMore) html += '<button class="load-more" data-action="load-more">Загрузить более ранние сообщения</button>';
  let lastDay = '';
  for (const m of S.messages) {
    const day = new Date(m.created_at).toDateString();
    if (day !== lastDay) {
      html += `<div class="date-sep"><span>${fmtDate(m.created_at)}</span></div>`;
      lastDay = day;
    }
    html += messageHTML(m);
  }
  if (S.messages.length === 0) {
    html += `<div class="empty-state"><div class="big">${icon('message', 44)}</div><h2>Начало канала «${esc(activeChannel().name)}»</h2><p>Напишите первое сообщение!</p></div>`;
  }
  box.innerHTML = html;
  box.scrollTop = prevTop;
}

function scrollToBottom() {
  const box = $('#messages');
  box.scrollTop = box.scrollHeight;
}

function nearBottom() {
  const box = $('#messages');
  return box.scrollHeight - box.scrollTop - box.clientHeight < 90;
}

function appendMessage(m) {
  if (S.messages.some((x) => x.id === m.id)) return;
  const stick = nearBottom();
  S.messages.push(m);
  if (S.messages.length > 400) S.messages = S.messages.slice(-400);
  renderMessages();
  if (stick) scrollToBottom();
}

function renderComposer() {
  const wrap = $('#composer-wrap');
  const c = activeChannel();
  if (!c) { wrap.innerHTML = ''; return; }
  const me = myMember();
  if (me && me.muted_until > Date.now()) {
    wrap.innerHTML = `<div class="mute-note">${icon('mic-off', 16)} Вы в муте до ${fmtDateTime(me.muted_until)}. Отправка сообщений недоступна.</div>`;
    return;
  }
  if (!hasPerm(PERMS.SEND)) {
    wrap.innerHTML = '<div class="mute-note">У вашей роли нет права отправлять сообщения в этом канале.</div>';
    return;
  }
  let ph = `Написать в #${c.name}…`;
  if (S.detail && S.detail.guild.kind === 'dm') {
    const m = S.detail.members.find((x) => x.user.id !== S.me.id);
    ph = m ? `Написать ${m.user.username}…` : 'Написать сообщение…';
  }
  const existing = wrap.querySelector('#composer');
  if (existing) { existing.placeholder = ph; return; }
  wrap.innerHTML = `
    <div id="upload-bar" class="hidden"></div>
    <div class="composer-card">
      <button class="composer-attach" id="attach-btn" title="Прикрепить файл (TXT, PDF, EXE, ZIP, APK, MP3, MP4)">${icon('paperclip', 18)}</button>
      <textarea id="composer" rows="1" maxlength="2000" placeholder="${esc(ph)}"></textarea>
      <button class="composer-send" id="send-btn" title="Отправить (Enter)">${icon('send', 18)}</button>
    </div>
    <div class="composer-hint"><b>Enter</b> — отправить · <b>Shift+Enter</b> — новая строка · скрепка — файл</div>
    <input type="file" id="file-input" class="hidden" accept=".txt,.pdf,.exe,.zip,.apk,.mp3,.mp4">`;
  $('#send-btn').onclick = sendMessage;
  $('#attach-btn').onclick = () => { const fi = $('#file-input'); if (fi) fi.click(); };
  $('#file-input').onchange = (e) => {
    const f = e.target.files && e.target.files[0];
    e.target.value = '';
    if (f) uploadFile(f);
  };
  const ta = $('#composer');
  ta.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      sendMessage();
    }
  });
  ta.addEventListener('input', () => {
    ta.style.height = 'auto';
    ta.style.height = Math.min(160, ta.scrollHeight) + 'px';
    const now = Date.now();
    if (now - S.lastTypingSent > 2500) {
      S.lastTypingSent = now;
      wsSend({ type: 'typing', data: { channel_id: S.channelId } });
    }
  });
}

function renderTyping() {
  const box = $('#typing');
  const map = S.typing.get(S.channelId);
  if (!map || map.size === 0) { box.textContent = ''; return; }
  const names = [...map.keys()].filter((id) => !S.me || id !== S.me.id).map((id) => userById(id).username);
  if (names.length === 0) { box.textContent = ''; return; }
  if (names.length === 1) box.textContent = names[0] + ' печатает…';
  else if (names.length === 2) box.textContent = names.join(' и ') + ' печатают…';
  else box.textContent = 'Несколько человек печатают…';
}

/* ---------- Рендер: участники ---------- */

function renderMembers() {
  const box = $('#members');
  if (!S.detail || S.detail.guild.kind === 'dm') { box.innerHTML = ''; box.classList.add('hidden'); return; }
  box.classList.toggle('hidden', !S.membersOpen);
  const online = [], offline = [];
  for (const m of S.detail.members) (m.online ? online : offline).push(m);
  const row = (m) => {
    const owner = m.user.id === S.detail.guild.owner_id;
    const muted = m.muted_until > Date.now();
    return `
      <div class="member ${m.online ? '' : 'offline'}" data-user="${m.user.id}">
        <div class="av-wrap">${avatarHTML(m.user, 32)}${m.online ? '<span class="online-dot"></span>' : ''}</div>
        <span class="m-name" style="color:${esc(roleColorFor(m.user.id))}">${esc(m.user.username)}</span>
        ${muted ? '<span class="m-badge" title="В муте">' + icon('mic-off', 14) + '</span>' : ''}
        ${m.user.founder ? '<span class="m-badge founder" title="Owner Raut — создатель приложения">' + icon('shield', 14) + '</span>' : ''}
        ${owner ? '<span class="m-badge owner" title="Владелец сервера">' + icon('crown', 14) + '</span>' : ''}
      </div>`;
  };
  let html = `<div class="drawer-head"><h3>Участники</h3>
    <button class="modal-x" data-action="toggle-members" title="Скрыть панель">${icon('x', 16)}</button></div>`;
  html += `<div class="m-section">В сети — ${online.length}</div>` + online.map(row).join('');
  if (offline.length) html += `<div class="m-section">Не в сети — ${offline.length}</div>` + offline.map(row).join('');
  box.innerHTML = html;
}

function renderAll() {
  renderRail();
  renderSidebar();
  renderChatHeader();
  renderMessages();
  renderComposer();
  renderMembers();
  renderUserPanel();
  renderTyping();
}

/* ---------- Действия ---------- */

async function selectGuild(id) {
  S.dmMode = false;
  if (S.guildId === id && S.detail) return;
  S.guildId = id;
  S.channelId = null;
  S.messages = [];
  S.unreadGuilds.delete(id);
  S.detail = null;
  renderRail();
  await loadGuild();
}

async function loadGuild() {
  if (!S.guildId) { renderEmptyChat(); return; }
  try {
    const d = await api('GET', '/api/guilds/' + S.guildId);
    S.detail = d;
    S.voice = d.voice || {};
    for (const m of d.members) cacheUser(m.user);
    const cur = d.channels.find((c) => c.id === S.channelId);
    if (!cur || cur.kind === 'voice') {
      const firstText = d.channels.find((c) => c.kind !== 'voice');
      S.channelId = firstText ? firstText.id : null;
    }
    await loadMessages();
    renderAll();
  } catch (e) { toast(e.message, 'error'); }
}

async function selectChannel(id) {
  if (S.channelId === id) return;
  S.channelId = id;
  S.unreadChannels.delete(id);
  await loadMessages();
  renderSidebar();
  renderChatHeader();
  renderMessages();
  renderComposer();
  renderTyping();
  scrollToBottom();
  const ta = $('#composer');
  if (ta) ta.focus();
}

async function loadMessages() {
  if (!S.channelId) { S.messages = []; return; }
  try {
    const msgs = await api('GET', `/api/channels/${S.channelId}/messages?limit=50`);
    S.messages = msgs;
    S.hasMore = msgs.length === 50;
    for (const m of msgs) cacheUser(m.author);
    S.unreadChannels.delete(S.channelId);
  } catch (e) { toast(e.message, 'error'); }
}

async function loadOlder() {
  if (!S.channelId || S.messages.length === 0) return;
  const box = $('#messages');
  const oldHeight = box.scrollHeight;
  try {
    const msgs = await api('GET', `/api/channels/${S.channelId}/messages?limit=50&before=${S.messages[0].id}`);
    S.hasMore = msgs.length === 50;
    S.messages = msgs.concat(S.messages);
    for (const m of msgs) cacheUser(m.author);
    renderMessages();
    box.scrollTop = box.scrollHeight - oldHeight;
  } catch (e) { toast(e.message, 'error'); }
}

async function sendMessage() {
  const ta = $('#composer');
  if (!ta) return;
  const content = ta.value.trim();
  if (!content) return;
  ta.value = '';
  ta.style.height = 'auto';
  try {
    const m = await api('POST', `/api/channels/${S.channelId}/messages`, { content });
    appendMessage(m);
    scrollToBottom();
  } catch (e) {
    toast(e.message, 'error');
    ta.value = content;
  }
}

function removeMessageLocal(id) {
  const i = S.messages.findIndex((m) => m.id === id);
  if (i >= 0) {
    S.messages.splice(i, 1);
    renderMessages();
  }
}

/* ---------- Файлы ---------- */

const FILE_EXT_ICON = {
  txt: 'file-text', pdf: 'file-text', exe: 'package', zip: 'archive',
  apk: 'package', mp3: 'music', mp4: 'video',
};

function fileExt(name) {
  const i = String(name).lastIndexOf('.');
  return i >= 0 ? String(name).slice(i + 1).toLowerCase() : '';
}

function fmtSize(bytes) {
  const n = Number(bytes) || 0;
  if (n < 1024) return n + ' Б';
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' КБ';
  if (n < 1024 * 1024 * 1024) return (n / 1024 / 1024).toFixed(1) + ' МБ';
  return (n / 1024 / 1024 / 1024).toFixed(2) + ' ГБ';
}

// Ссылка на файл с токеном (для <audio>/<video> и скачивания).
function fileURL(f, download) {
  return f.url + '?token=' + encodeURIComponent(S.token) + (download ? '&download=1' : '');
}

async function uploadFile(file) {
  if (!S.channelId) { toast('Сначала выберите канал', 'error'); return; }
  const ext = fileExt(file.name);
  if (!FILE_EXT_ICON[ext]) { toast('Поддерживаются файлы: TXT, PDF, EXE, ZIP, APK, MP3, MP4', 'error'); return; }
  if (file.size > 100 * 1024 * 1024) { toast('Файл слишком большой (максимум 100 МБ)', 'error'); return; }
  const bar = $('#upload-bar');
  if (bar) {
    bar.classList.remove('hidden');
    bar.innerHTML = `${icon('paperclip', 15)} Загрузка «${esc(file.name)}» (${fmtSize(file.size)})…`;
  }
  const ta = $('#composer');
  const caption = ta ? ta.value.trim() : '';
  const fd = new FormData();
  fd.append('file', file);
  if (caption) fd.append('content', caption);
  try {
    const m = await apiUpload(`/api/channels/${S.channelId}/files`, fd);
    if (ta) { ta.value = ''; ta.style.height = 'auto'; }
    appendMessage(m);
    scrollToBottom();
    snd('message');
  } catch (e) {
    toast(e.message, 'error');
  } finally {
    if (bar) { bar.classList.add('hidden'); bar.innerHTML = ''; }
  }
}

// Карточка прикреплённого файла в сообщении.
function fileHTML(f) {
  if (!f) return '';
  const ext = fileExt(f.name);
  const ic = FILE_EXT_ICON[ext] || 'file';
  const url = fileURL(f, false);
  const dl = fileURL(f, true);
  let preview = '';
  if (ext === 'mp3') {
    preview = `<audio class="file-audio" controls preload="metadata" src="${esc(url)}"></audio>`;
  } else if (ext === 'mp4') {
    preview = `<video class="file-video" controls preload="metadata" src="${esc(url)}"></video>`;
  }
  return `<div class="file-card">
    <div class="file-head">
      <span class="file-ico">${icon(ic, 20)}</span>
      <span class="file-meta">
        <span class="file-name" title="${esc(f.name)}">${esc(f.name)}</span>
        <span class="file-size">${esc(ext.toUpperCase())} · ${fmtSize(f.size)}</span>
      </span>
      <a class="file-dl" href="${esc(dl)}" download="${esc(f.name)}" title="Скачать">${icon('download', 17)}</a>
    </div>
    ${preview}
  </div>`;
}

async function doLogout() {
  try { await api('POST', '/api/auth/logout'); } catch (e) { /* не важно */ }
  logoutLocal();
}

/* ---------- Модальные окна: серверы и каналы ---------- */

function newGuildModal() {
  openModal('Создать сервер', `
    <p class="modal-text">Сервер — это пространство для общения: каналы, участники и роли.</p>
    <div class="field" style="margin-top:12px"><label>Название сервера</label>
      <input type="text" id="g-name" maxlength="64" placeholder="Например, Друзья" required></div>
    <div class="modal-actions">
      <button class="btn secondary" data-x="cancel">Отмена</button>
      <button class="btn" data-x="ok">Создать</button>
    </div>`, {
    onMount(ov) {
      ov.querySelector('[data-x=cancel]').onclick = closeModal;
      const submit = async () => {
        const name = ov.querySelector('#g-name').value.trim();
        if (!name) { toast('Введите название сервера', 'error'); return; }
        try {
          const g = await api('POST', '/api/guilds', { name });
          closeModal();
          if (!S.guilds.some((x) => x.id === g.id)) S.guilds.push(g);
          await selectGuild(g.id);
          toast('Сервер «' + g.name + '» создан', 'ok');
        } catch (e) { toast(e.message, 'error'); }
      };
      ov.querySelector('[data-x=ok]').onclick = submit;
      ov.querySelector('#g-name').addEventListener('keydown', (e) => { if (e.key === 'Enter') submit(); });
    },
  });
}

// Подключение этого окна к серверу друга через СОБСТВЕННЫЙ localhost (прокси).
// Друг обращается к http://127.0.0.1:<порт> — это защищённый контекст: микрофон,
// звонки и комнаты работают, а чужой самоподписанный сертификат браузеру не
// показывается (нет ошибки TLS и надписи «не защищено»). Локальный сервер сам
// пересылает запросы и WebSocket на сервер друга.
async function connectToRemote(targetBase, code) {
  toast('Подключаюсь к серверу друга…');
  try {
    const res = await api('POST', '/api/remote/connect', { url: targetBase });
    const tail = code ? '/#invite=' + encodeURIComponent(code) : '/';
    location.href = res.local_url + tail;
  } catch (e) {
    toast('Не удалось подключиться: ' + e.message, 'error');
  }
}

function joinModal(prefill) {
  openModal('Присоединиться к серверу', `
    <p class="modal-text">Вставьте код приглашения или ссылку целиком.</p>
    <div class="field" style="margin-top:12px"><label>Код или ссылка приглашения</label>
      <input type="text" id="j-code" placeholder="Например, Ab3dEf7K или http://…/#invite=Ab3dEf7K" value="${esc(prefill || '')}"></div>
    <div id="j-preview"></div>
    <div class="modal-actions">
      <button class="btn secondary" data-x="cancel">Отмена</button>
      <button class="btn" data-x="ok">Присоединиться</button>
    </div>`, {
    onMount(ov) {
      ov.querySelector('[data-x=cancel]').onclick = closeModal;
      const parseCode = (v) => {
        const m = v.match(/invite=([A-Za-z0-9]+)/);
        if (m) return m[1];
        return v.trim().replace(/^#/, '');
      };
      const input = ov.querySelector('#j-code');
      const preview = ov.querySelector('#j-preview');
      // Адреса, за которыми стоит ЭТОТ сервер: текущий хост + его LAN-IP.
      const localAliases = ['127.0.0.1', 'localhost', '::1'];
      let ownHosts = [location.hostname].concat(localAliases);
      fetch('/api/health').then((r) => r.json()).then((h) => {
        ownHosts = ownHosts.concat(h.lan_ips || []);
      }).catch(() => {});
      // Если ссылка ведёт на адрес, не похожий на этот сервер, — готовим подсказку.
      // Присоединение при этом НЕ блокируем: решает сервер (код может существовать локально).
      const linkTarget = (v) => {
        const m = v.trim().match(/^(https?):\/\/([^/#]+)/i);
        if (!m) return null;
        const hostport = m[2];
        const pm = hostport.match(/^(.*?):(\d+)$/);
        const host = (pm ? pm[1] : hostport).replace(/^\[|\]$/g, '');
        const port = pm ? pm[2] : '';
        if (localAliases.includes(host) || ownHosts.includes(host)) return null;
        return { scheme: m[1].toLowerCase(), host, port, hostport };
      };
      // Базовый адрес сервера друга (как в ссылке) — его проксирует наш localhost.
      const remoteTarget = (t) => {
        const hp = t.host.includes(':') ? '[' + t.host + ']' : t.host;
        return t.scheme + '://' + hp + (t.port ? ':' + t.port : '');
      };
      const foreignPanel = (t) => {
        preview.innerHTML = `<div class="hint-connect"><b>Это приглашение на сервер друга (${esc(t.host)}).</b><br>
          Это окно подключится к его серверу через ваш компьютер — сообщения, голос и звонки
          будут работать, без ошибки сертификата и надписи «не защищено».
          <div class="mod-actions" style="margin-top:10px">
            <button class="btn small" data-x="connect-remote">${icon('arrow-right', 14)} Подключиться к серверу друга</button>
          </div>
          <div class="hint-sub">Не открывается? Попросите друга разрешить Raut доступ в сети (брандмауэр Windows) и попробуйте снова.</div>
        </div>`;
        preview.querySelector('[data-x=connect-remote]').onclick = () => connectToRemote(remoteTarget(t), parseCode(input.value));
      };
      const notFoundHint = () => {
        preview.innerHTML = `<div class="hint-warn"><b>Приглашение не найдено на этом сервере.</b><br>
          Частая причина: в ссылке адрес <code>127.0.0.1</code> — он означает «компьютер отправителя», а не ваш,
          поэтому ссылка открыла ваш собственный сервер, где этого приглашения нет.<br>
          Попросите друга нажать «пригласить» и скопировать <b>«Ссылку для друга»</b> — с IP-адресом его компьютера.
          Вы должны быть в одной сети (общий Wi-Fi/роутер).</div>`;
      };
      let infoTimer = null;
      const showPreview = async () => {
        const code = parseCode(input.value);
        if (!code) { preview.innerHTML = ''; return; }
        const t = linkTarget(input.value);
        try {
          const info = await api('GET', '/api/invites/' + encodeURIComponent(code));
          preview.innerHTML = `<p class="modal-text">Сервер: <b style="color:var(--text)">${esc(info.guild_name)}</b> · участников: ${info.member_count}</p>`;
        } catch (e) { if (t) foreignPanel(t); else preview.innerHTML = ''; }
      };
      input.addEventListener('input', () => { clearTimeout(infoTimer); infoTimer = setTimeout(showPreview, 350); });
      if (prefill) showPreview();
      ov.querySelector('[data-x=ok]').onclick = async () => {
        const code = parseCode(input.value);
        if (!code) { toast('Введите код приглашения', 'error'); return; }
        const t = linkTarget(input.value);
        try {
          const g = await api('POST', '/api/invites/' + encodeURIComponent(code) + '/join');
          closeModal();
          if (!S.guilds.some((x) => x.id === g.id)) S.guilds.push(g);
          await selectGuild(g.id);
          toast('Вы на сервере «' + g.name + '»', 'ok');
        } catch (e) {
          if (/не найдено|устарело/i.test(e.message)) {
            // Кода нет на этом сервере, а ссылка ведёт на другой компьютер —
            // подключаемся к серверу друга через свой localhost.
            if (t) { connectToRemote(remoteTarget(t), code); return; }
            notFoundHint();
            toast('Приглашение не найдено', 'error');
          } else toast(e.message, 'error');
        }
      };
    },
  });
}

async function inviteModal() {
  if (!S.detail) return;
  try {
    const [inv, info] = await Promise.all([
      api('POST', `/api/guilds/${S.guildId}/invites`),
      fetch('/api/health').then((r) => r.json()).catch(() => null),
    ]);
    const localAliases = ['127.0.0.1', 'localhost', '::1'];
    const isLocal = localAliases.includes(location.hostname);
    const lanIps = (info && info.lan_ips) || [];
    const httpPort = location.protocol === 'https:'
      ? String(((info && info.https_port) || parseInt(location.port, 10) || 443) - 1)
      : (location.port || '80');
    // Главная ссылка — та, которую реально можно отправить другу:
    // 127.0.0.1 на компьютере друга означает его собственный компьютер, а не ваш.
    const localLink = location.origin + inv.path;
    const shareLink = (isLocal && lanIps.length) ? `http://${lanIps[0]}:${httpPort}${inv.path}` : localLink;
    const forFriend = shareLink !== localLink;
    openModal('Пригласить на сервер', `
      <p class="modal-text">Отправьте другу ссылку — он сможет войти на сервер «${esc(inv.guild_name)}» после регистрации.
      Друг должен быть в одной сети с вами (общий Wi-Fi/роутер), а Raut на вашем компьютере — запущен.</p>
      <div class="section-title">${forFriend ? 'Ссылка для друга — скопируйте и отправьте' : 'Ссылка-приглашение'}</div>
      <div class="invite-link"><code id="inv-link">${esc(shareLink)}</code>
        <button class="btn small" data-x="copy">Скопировать</button></div>
      ${forFriend ? `<p class="modal-text" style="font-size:12px">В ссылке указан IP вашего компьютера в сети. Адрес ${esc(location.hostname)} («этот компьютер») другу не подходит — у него он откроет его собственный компьютер.</p>` : ''}
      <p class="modal-text" style="font-size:13px">Код приглашения: <b style="color:var(--text)">${esc(inv.code)}</b> — работает только на этом сервере.</p>
      <div id="inv-lan"></div>
      <div class="modal-actions"><button class="btn secondary" data-x="close">Закрыть</button></div>`, {
      onMount(ov) {
        ov.querySelector('[data-x=close]').onclick = closeModal;
        const copyText = async (text, codeEl) => {
          try {
            await navigator.clipboard.writeText(text);
            toast('Ссылка скопирована', 'ok');
          } catch (e) {
            const range = document.createRange();
            range.selectNodeContents(codeEl);
            const sel = window.getSelection();
            sel.removeAllRanges();
            sel.addRange(range);
            toast('Выделите и скопируйте ссылку вручную (Ctrl+C)');
          }
        };
        ov.querySelector('[data-x=copy]').onclick = () => copyText(shareLink, ov.querySelector('#inv-link'));
        const box = ov.querySelector('#inv-lan');
        let html = '';
        if (forFriend) {
          html += `<div class="section-title">Только на этом компьютере</div>
            <div class="invite-link"><code id="inv-local">${esc(localLink)}</code>
              <button class="btn small" data-x="copy-local">Скопировать</button></div>`;
        }
        if (info && info.https_port && lanIps.length) {
          html += '<div class="section-title">Для звонков с других устройств (HTTPS)</div>';
          lanIps.forEach((ip, i) => {
            const lanLink = `https://${ip}:${info.https_port}${inv.path}`;
            html += `<div class="invite-link"><code id="inv-lan-${i}">${esc(lanLink)}</code>
              <button class="btn small" data-lan="${i}">Скопировать</button></div>`;
          });
          html += '<p class="modal-text" style="font-size:12px">При первом открытии браузер предупредит о самоподписанном сертификате — нажмите «Дополнительно» → «Перейти». Это нормально для домашнего сервера.</p>';
        } else if (isLocal && !lanIps.length) {
          html += '<div class="hint-warn"><b>Локальная сеть не обнаружена.</b> Ссылка работает только на этом компьютере. Подключитесь к Wi-Fi/роутеру и откройте это окно заново — появится ссылка для друга.</div>';
        }
        box.innerHTML = html;
        const copyLocal = ov.querySelector('[data-x=copy-local]');
        if (copyLocal) copyLocal.onclick = () => copyText(localLink, ov.querySelector('#inv-local'));
        box.querySelectorAll('[data-lan]').forEach((b) => {
          b.onclick = () => copyText(box.querySelector('#inv-lan-' + b.dataset.lan).textContent, box.querySelector('#inv-lan-' + b.dataset.lan));
        });
      },
    });
  } catch (e) { toast(e.message, 'error'); }
}

function channelModal(existing, kind) {
  const isEdit = !!existing;
  const isVoice = isEdit ? existing.kind === 'voice' : kind === 'voice';
  let selKind = isVoice ? 'voice' : 'text';
  const title = isEdit ? (isVoice ? 'Переименовать комнату' : 'Переименовать канал')
    : (isVoice ? 'Создать голосовую комнату' : 'Создать канал');
  openModal(title, `
    ${!isEdit ? `<div class="field"><label>Тип</label>
      <div class="kind-pick">
        <button class="kind-opt ${selKind === 'text' ? 'on' : ''}" data-kind="text">${icon('hash', 16)} Текстовый</button>
        <button class="kind-opt ${selKind === 'voice' ? 'on' : ''}" data-kind="voice">${icon('volume-2', 16)} Голосовой</button>
      </div></div>` : ''}
    <div class="field"><label>Название</label>
      <input type="text" id="c-name" maxlength="64" placeholder="${isVoice ? 'например, Голосовой чат' : 'например, флудилка'}" value="${esc(existing ? existing.name : '')}">
      <div class="hint">Пробелы заменяются дефисами, буквы — строчными.</div></div>
    <div class="modal-actions">
      ${isEdit ? '<button class="btn danger" data-x="del" style="margin-right:auto">Удалить</button>' : ''}
      <button class="btn secondary" data-x="cancel">Отмена</button>
      <button class="btn" data-x="ok">${isEdit ? 'Сохранить' : 'Создать'}</button>
    </div>`, {
    onMount(ov) {
      ov.querySelector('[data-x=cancel]').onclick = closeModal;
      ov.querySelectorAll('.kind-opt').forEach((b) => {
        b.onclick = () => {
          selKind = b.dataset.kind;
          ov.querySelectorAll('.kind-opt').forEach((x) => x.classList.toggle('on', x.dataset.kind === selKind));
        };
      });
      const submit = async () => {
        const name = ov.querySelector('#c-name').value.trim();
        if (!name) { toast('Введите название', 'error'); return; }
        try {
          if (isEdit) {
            await api('PATCH', '/api/channels/' + existing.id, { name });
            toast(isVoice ? 'Комната переименована' : 'Канал переименован', 'ok');
          } else {
            const c = await api('POST', `/api/guilds/${S.guildId}/channels`, { name, kind: selKind });
            if (S.detail) S.detail.channels.push(c);
            if (c.kind !== 'voice') await selectChannel(c.id);
            toast((c.kind === 'voice' ? 'Голосовая комната «' : 'Канал #') + c.name + (c.kind === 'voice' ? '» создана' : ' создан'), 'ok');
          }
          closeModal();
          renderSidebar();
          renderChatHeader();
        } catch (e) { toast(e.message, 'error'); }
      };
      ov.querySelector('[data-x=ok]').onclick = submit;
      ov.querySelector('#c-name').addEventListener('keydown', (e) => { if (e.key === 'Enter') submit(); });
      const del = ov.querySelector('[data-x=del]');
      if (del) del.onclick = () => {
        confirmModal(isVoice ? 'Удалить комнату?' : 'Удалить канал?',
          isVoice ? `Голосовая комната «${existing.name}» будет удалена, участники отключены.`
            : `Канал #${existing.name} и все его сообщения будут удалены безвозвратно.`, async () => {
          await api('DELETE', '/api/channels/' + existing.id);
          closeModal();
          toast(isVoice ? 'Комната удалена' : 'Канал удалён', 'ok');
        }, { yesLabel: 'Удалить' });
      };
    },
  });
}

/* ---------- Настройки сервера ---------- */

function settingsModal(tab) {
  tab = tab || 'overview';
  const g = S.detail.guild;
  const iAmOwner = g.owner_id === S.me.id;
  const body = `
    <div class="tabs">
      <button data-tab="overview" class="${tab === 'overview' ? 'active' : ''}">Обзор</button>
      ${hasPerm(PERMS.MANAGE_ROLES) ? `<button data-tab="roles" class="${tab === 'roles' ? 'active' : ''}">Роли</button>` : ''}
      ${hasPerm(PERMS.BAN) ? `<button data-tab="bans" class="${tab === 'bans' ? 'active' : ''}">Баны</button>` : ''}
    </div>
    <div id="settings-body"></div>`;
  openModal('Настройки — ' + g.name, body, {
    wide: true,
    onMount(ov) {
      ov.querySelectorAll('.tabs button').forEach((b) => { b.onclick = () => settingsModal(b.dataset.tab); });
      const box = ov.querySelector('#settings-body');
      if (tab === 'overview') renderSettingsOverview(box, iAmOwner);
      else if (tab === 'roles') renderSettingsRoles(box);
      else if (tab === 'bans') renderSettingsBans(box);
    },
  });
}

function renderSettingsOverview(box, iAmOwner) {
  const g = S.detail.guild;
  const canRename = iAmOwner || hasPerm(PERMS.ADMIN);
  box.innerHTML = `
    ${canRename ? `<div class="field"><label>Название сервера</label>
      <div style="display:flex;gap:8px">
        <input type="text" id="s-gname" maxlength="64" value="${esc(g.name)}" style="flex:1">
        <button class="btn" data-x="rename">Сохранить</button>
      </div></div>` : ''}
    <p class="modal-text">Создан ${fmtDate(g.created_at)} · участников: ${S.detail.members.length}</p>
    <div class="section-title">${iAmOwner ? 'Опасная зона' : 'Членство'}</div>
    <div style="display:flex;gap:10px;flex-wrap:wrap">
      ${iAmOwner
        ? '<button class="btn danger" data-x="delete">Удалить сервер</button>'
        : '<button class="btn danger" data-x="leave">Покинуть сервер</button>'}
    </div>`;
  const renameBtn = box.querySelector('[data-x=rename]');
  if (renameBtn) renameBtn.onclick = async () => {
    try {
      await api('PATCH', '/api/guilds/' + g.id, { name: box.querySelector('#s-gname').value.trim() });
      toast('Название сохранено', 'ok');
    } catch (e) { toast(e.message, 'error'); }
  };
  const del = box.querySelector('[data-x=delete]');
  if (del) del.onclick = () => {
    confirmModal('Удалить сервер?', `Сервер «${g.name}», все каналы и сообщения будут удалены безвозвратно.`, async () => {
      await api('DELETE', '/api/guilds/' + g.id);
      closeModal();
      toast('Сервер удалён', 'ok');
    }, { yesLabel: 'Удалить навсегда' });
  };
  const leave = box.querySelector('[data-x=leave]');
  if (leave) leave.onclick = () => {
    confirmModal('Покинуть сервер?', `Вы выйдете с сервера «${g.name}». Вернуться можно по приглашению.`, async () => {
      await api('POST', '/api/guilds/' + g.id + '/leave');
      closeModal();
    }, { yesLabel: 'Покинуть' });
  };
}

function renderSettingsRoles(box) {
  const roles = S.detail.roles;
  let html = '<button class="btn small" data-x="new-role" style="margin-bottom:12px">+ Создать роль</button>';
  for (const r of roles) {
    html += `
      <div class="role-row">
        <span class="role-dot" style="background:${esc(r.color || '#a68f88')}"></span>
        <span class="r-name">${esc(r.name)}</span>
        ${r.is_default ? '<span class="r-tag">по умолчанию</span>' : `
          <button class="btn small secondary" data-edit-role="${r.id}">Изменить</button>
          <button class="btn small ghost" data-del-role="${r.id}">Удалить</button>`}
      </div>`;
  }
  box.innerHTML = html;
  box.querySelector('[data-x=new-role]').onclick = () => roleModal(null);
  box.querySelectorAll('[data-edit-role]').forEach((b) => {
    b.onclick = () => roleModal(S.detail.roles.find((r) => r.id === Number(b.dataset.editRole)));
  });
  box.querySelectorAll('[data-del-role]').forEach((b) => {
    b.onclick = () => {
      const r = S.detail.roles.find((x) => x.id === Number(b.dataset.delRole));
      confirmModal('Удалить роль?', `Роль «${r.name}» будет снята со всех участников и удалена.`, async () => {
        await api('DELETE', '/api/roles/' + r.id);
        closeModal();
        toast('Роль удалена', 'ok');
      }, { yesLabel: 'Удалить' });
    };
  });
}

function roleModal(role) {
  const isEdit = !!role;
  const iAmOwner = S.detail.guild.owner_id === S.me.id;
  const perms = role ? role.permissions : (PERMS.VIEW | PERMS.SEND);
  const permChecks = PERM_LABELS.map(([bit, label]) => {
    const disabled = bit === PERMS.ADMIN && !iAmOwner;
    return `<label class="perm-item"><input type="checkbox" data-perm="${bit}"
      ${perms & bit ? 'checked' : ''} ${disabled ? 'disabled' : ''}><span>${esc(label)}</span></label>`;
  }).join('');
  openModal(isEdit ? 'Изменить роль' : 'Новая роль', `
    <div style="display:flex;gap:12px;align-items:flex-end">
      <div class="field" style="flex:1"><label>Название роли</label>
        <input type="text" id="r-name" maxlength="64" value="${esc(role ? role.name : '')}" placeholder="Например, Модератор"></div>
      <div class="field"><label>Цвет</label>
        <input type="color" class="color-input" id="r-color" value="${esc(role && role.color ? role.color : '#a68f88')}"></div>
    </div>
    <div class="section-title">Права</div>
    <div class="perm-grid">${permChecks}</div>
    ${!iAmOwner ? '<p class="modal-text" style="font-size:12.5px">Право «Администратор» выдаёт только владелец сервера.</p>' : ''}
    <div class="modal-actions">
      <button class="btn secondary" data-x="cancel">Отмена</button>
      <button class="btn" data-x="ok">${isEdit ? 'Сохранить' : 'Создать'}</button>
    </div>`, {
    onMount(ov) {
      ov.querySelector('[data-x=cancel]').onclick = () => settingsModal('roles');
      ov.querySelector('[data-x=ok]').onclick = async () => {
        const name = ov.querySelector('#r-name').value.trim();
        if (!name) { toast('Введите название роли', 'error'); return; }
        let p = 0;
        ov.querySelectorAll('[data-perm]').forEach((c) => { if (c.checked) p |= Number(c.dataset.perm); });
        const color = ov.querySelector('#r-color').value;
        try {
          if (isEdit) {
            await api('PATCH', '/api/roles/' + role.id, { name, color, permissions: p });
            toast('Роль сохранена', 'ok');
          } else {
            await api('POST', `/api/guilds/${S.guildId}/roles`, { name, color, permissions: p });
            toast('Роль создана', 'ok');
          }
          settingsModal('roles');
        } catch (e) { toast(e.message, 'error'); }
      };
    },
  });
}

async function renderSettingsBans(box) {
  box.innerHTML = '<p class="modal-text">Загрузка…</p>';
  try {
    const bans = await api('GET', `/api/guilds/${S.guildId}/bans`);
    if (bans.length === 0) {
      box.innerHTML = '<p class="modal-text">Список банов пуст. Забанить участника можно через его профиль в списке участников.</p>';
      return;
    }
    let html = '';
    for (const b of bans) {
      html += `
        <div class="role-row">
          ${avatarHTML(b.user, 28)}
          <span class="r-name">${esc(b.user ? b.user.username : 'ID ' + b.user_id)}</span>
          <span class="r-tag">${esc(b.reason || 'без причины')} · ${fmtDate(b.created_at)}</span>
          <button class="btn small secondary" data-unban="${b.user_id}">Разбанить</button>
        </div>`;
    }
    box.innerHTML = html;
    box.querySelectorAll('[data-unban]').forEach((btn) => {
      btn.onclick = async () => {
        try {
          await api('DELETE', `/api/guilds/${S.guildId}/bans/${btn.dataset.unban}`);
          toast('Пользователь разбанен', 'ok');
          renderSettingsBans(box);
        } catch (e) { toast(e.message, 'error'); }
      };
    });
  } catch (e) { box.innerHTML = `<p class="modal-text">${esc(e.message)}</p>`; }
}

/* ---------- Профиль участника и модерация ---------- */

function memberModal(uid) {
  const m = memberById(uid);
  if (!m) return;
  const u = m.user;
  const owner = uid === S.detail.guild.owner_id;
  const muted = m.muted_until > Date.now();
  const moderatable = canModerate(uid);
  const iAmOwner = S.detail.guild.owner_id === S.me.id;

  const roleChips = m.role_ids.map((rid) => {
    const r = S.detail.roles.find((x) => x.id === rid);
    if (!r) return '';
    return `<span class="chip"><span class="role-dot" style="background:${esc(r.color || '#a68f88')}"></span>${esc(r.name)}</span>`;
  }).join('');

  let actions = '';
  if (uid !== S.me.id) {
    actions += `<div class="mod-actions" style="margin-bottom:4px">
      <button class="btn small" data-x="call" ${m.online ? '' : 'disabled title="Собеседник не в сети"'}>${icon('phone', 15)} Позвонить</button>
    </div>`;
  }
  if (moderatable) {
    if (hasPerm(PERMS.MANAGE_ROLES)) {
      const checks = S.detail.roles.filter((r) => !r.is_default).map((r) => {
        const dis = (r.permissions & PERMS.ADMIN) && !iAmOwner;
        return `<label class="perm-item"><input type="checkbox" data-mrole="${r.id}"
          ${m.role_ids.includes(r.id) ? 'checked' : ''} ${dis ? 'disabled' : ''}>
          <span><span class="role-dot" style="display:inline-block;width:9px;height:9px;border-radius:50%;background:${esc(r.color || '#a68f88')}"></span> ${esc(r.name)}</span></label>`;
      }).join('');
      if (checks) {
        actions += `<div class="section-title">Роли участника</div>
          <div class="perm-grid">${checks}</div>
          <button class="btn small" data-x="save-roles">Сохранить роли</button>`;
      }
    }
    if (hasPerm(PERMS.MUTE)) {
      actions += `<div class="section-title">Мут (блокировка чата)</div>
        <div class="mod-actions">
          ${muted ? `<button class="btn small secondary" data-x="unmute">Снять мут (до ${fmtDateTime(m.muted_until)})</button>` : `
            <button class="btn small secondary" data-mute="10">10 минут</button>
            <button class="btn small secondary" data-mute="60">1 час</button>
            <button class="btn small secondary" data-mute="1440">24 часа</button>`}
        </div>`;
    }
    if (hasPerm(PERMS.KICK) || hasPerm(PERMS.BAN)) {
      actions += `<div class="section-title">Модерация</div><div class="mod-actions">
        ${hasPerm(PERMS.KICK) ? '<button class="btn small danger" data-x="kick">Кикнуть</button>' : ''}
        ${hasPerm(PERMS.BAN) ? '<button class="btn small danger" data-x="ban">Забанить</button>' : ''}
      </div>`;
    }
  }

  openModal('Профиль участника', `
    <div class="profile-card">
      <div class="pc-banner" style="${bannerStyle(u)}"></div>
      <div class="pc-body">
        <div class="pc-ava">${avatarHTML(u, 80)}</div>
        <div class="mc-name" style="color:${esc(roleColorFor(uid))}">${esc(u.username)} ${founderBadge(u)} ${owner ? icon('crown', 18) : ''} ${muted ? icon('mic-off', 16) : ''}</div>
        ${u.status ? `<div class="pc-status">${esc(u.status)}</div>` : ''}
        <div class="mc-sub"><span class="pres-dot ${m.online ? 'on' : ''}"></span> ${m.online ? 'в сети' : 'не в сети'} · на сервере с ${fmtDate(m.joined_at)}</div>
        <div class="chips">${roleChips || '<span class="chip">Участник</span>'}</div>
        ${u.bio ? `<div class="pc-bio">${esc(u.bio)}</div>` : ''}
      </div>
    </div>
    ${actions || (owner ? '<p class="modal-text">Это владелец сервера.</p>' : '')}`, {
    onMount(ov) {
      const callBtn = ov.querySelector('[data-x=call]');
      if (callBtn) callBtn.onclick = () => { closeModal(); if (window.RautCall) window.RautCall.start(uid); };
      const saveRoles = ov.querySelector('[data-x=save-roles]');
      if (saveRoles) saveRoles.onclick = async () => {
        const ids = [];
        ov.querySelectorAll('[data-mrole]').forEach((c) => { if (c.checked) ids.push(Number(c.dataset.mrole)); });
        try {
          await api('PUT', `/api/guilds/${S.guildId}/members/${uid}/roles`, { role_ids: ids });
          closeModal();
          toast('Роли обновлены', 'ok');
        } catch (e) { toast(e.message, 'error'); }
      };
      ov.querySelectorAll('[data-mute]').forEach((b) => {
        b.onclick = async () => {
          try {
            await api('POST', `/api/guilds/${S.guildId}/members/${uid}/mute`, { minutes: Number(b.dataset.mute) });
            closeModal();
            toast('Мут выдан', 'ok');
          } catch (e) { toast(e.message, 'error'); }
        };
      });
      const unmute = ov.querySelector('[data-x=unmute]');
      if (unmute) unmute.onclick = async () => {
        try {
          await api('DELETE', `/api/guilds/${S.guildId}/members/${uid}/mute`);
          closeModal();
          toast('Мут снят', 'ok');
        } catch (e) { toast(e.message, 'error'); }
      };
      const kick = ov.querySelector('[data-x=kick]');
      if (kick) kick.onclick = () => {
        confirmModal('Кикнуть участника?', `${u.username} будет исключён(а) с сервера. Вернуться можно по приглашению.`, async () => {
          await api('POST', `/api/guilds/${S.guildId}/members/${uid}/kick`);
          closeModal();
          toast('Участник исключён', 'ok');
        }, { yesLabel: 'Кикнуть' });
      };
      const ban = ov.querySelector('[data-x=ban]');
      if (ban) ban.onclick = () => {
        confirmModal('Забанить участника?', `${u.username} будет заблокирован(а) на сервере и не сможет вернуться по приглашению.`, async (ov2) => {
          const reason = ov2.querySelector('#ban-reason').value.trim();
          await api('POST', `/api/guilds/${S.guildId}/bans`, { user_id: uid, reason });
          closeModal();
          toast('Участник забанен', 'ok');
        }, {
          yesLabel: 'Забанить',
          extraHTML: '<div class="field" style="margin-top:12px"><label>Причина (необязательно)</label><input type="text" id="ban-reason" maxlength="200"></div>',
        });
      };
    },
  });
}

/* ---------- Свой профиль ---------- */

function profileModal() {
  const u = S.me;
  const ACCENTS = ['#d0404b', '#e07b39', '#d9a441', '#46b07c', '#3aa6a0', '#4a7fd4', '#7a5fd0', '#c2559d'];
  let accent = u.accent || '';
  openModal('Мой профиль', `
    <div class="profile-card">
      <div class="pc-banner" id="p-banner" style="${bannerStyle(u)}"></div>
      <div class="pc-body">
        <div class="pc-ava" id="p-ava">${avatarHTML(u, 80)}</div>
        <div class="mc-name" id="p-name-preview">${esc(u.username)} ${founderBadge(u)}</div>
        <div class="pc-status" id="p-status-preview">${esc(u.status || '')}</div>
        <div class="mc-sub">В Raut с ${fmtDate(u.created_at)}</div>
      </div>
    </div>
    <div class="section-title">Оформление профиля</div>
    <div class="mod-actions" style="margin-bottom:12px">
      <label class="btn small secondary" style="cursor:pointer">${icon('user', 14)} Аватар<input type="file" id="p-file" accept="image/png,image/jpeg,image/gif" style="display:none"></label>
      <label class="btn small secondary" style="cursor:pointer">${icon('image', 14)} Баннер<input type="file" id="p-banner-file" accept="image/png,image/jpeg,image/gif" style="display:none"></label>
      <button class="btn small secondary" data-x="del-banner" ${u.banner_url ? '' : 'disabled'}>Убрать баннер</button>
    </div>
    <div class="field"><label>Статус — короткая строка под ником (до 80 символов)</label>
      <input type="text" id="p-status" maxlength="80" placeholder="Например: Работаю над проектом" value="${esc(u.status || '')}"></div>
    <div class="field"><label>О себе (до 300 символов)</label>
      <textarea id="p-bio" maxlength="300" rows="3" placeholder="Пара слов о себе — будут видны в вашем профиле">${esc(u.bio || '')}</textarea></div>
    <div class="field"><label>Акцентный цвет профиля</label>
      <div class="accent-swatches" id="p-accents">
        <button class="swatch ${!accent ? 'on' : ''}" data-accent="" style="background:var(--surface-2)" title="Без цвета"></button>
        ${ACCENTS.map((c) => `<button class="swatch ${accent === c ? 'on' : ''}" data-accent="${c}" style="background:${c}" title="${c}"></button>`).join('')}
        <input type="color" class="color-input" id="p-accent-custom" value="${accent || '#d0404b'}" title="Свой цвет">
      </div></div>
    <button class="btn" data-x="save-profile">${icon('check', 15)} Сохранить профиль</button>
    <div class="section-title">Ник</div>
    <div class="form-row">
      <input type="text" id="p-name" maxlength="32" value="${esc(u.username)}">
      <button class="btn" data-x="save-name">Сохранить</button>
    </div>
    <div class="section-title">Смена пароля</div>
    <div class="field"><input type="password" id="p-cur" placeholder="Текущий пароль"></div>
    <div class="form-row">
      <input type="password" id="p-new" placeholder="Новый пароль (мин. 8 символов)">
      <button class="btn" data-x="save-pass">Сменить</button>
    </div>
    <div class="section-title">Звуки</div>
    <div class="field">
      <label class="sound-toggle"><input type="checkbox" id="p-sound" ${soundOn() ? 'checked' : ''}> Звуки сообщений, звонков и голосовых комнат</label>
      <div class="sound-vol">
        <span>${icon('volume-2', 14)} Громкость</span>
        <input type="range" id="p-sound-vol" min="0" max="100" value="${Math.round((window.RautSound ? window.RautSound.volume : 0.6) * 100)}">
        <button class="btn small secondary" data-x="sound-test">Проверить</button>
      </div>
    </div>
    <div class="section-title">Сессия</div>
    <p class="modal-text" style="font-size:13px">Выход завершит сеанс на этом компьютере. Чтобы войти снова, понадобятся ник и пароль — держите их под рукой.</p>
    <div class="mod-actions">
      <button class="btn small secondary" data-x="logout">${icon('log-out', 14)} Выйти из аккаунта</button>
    </div>
    <div class="section-title">Мои данные (152-ФЗ)</div>
    <p class="modal-text" style="font-size:13px">Согласие на обработку ПДн дано ${fmtDateTime(u.consent_at)} (версия политики ${esc(u.consent_version || '1.0')}).
    Вы можете выгрузить свои данные или удалить аккаунт — сообщения будут обезличены.</p>
    <div class="mod-actions">
      <button class="btn small secondary" data-x="export">Выгрузить мои данные</button>
      <button class="btn small danger" data-x="delete-me">Удалить аккаунт</button>
    </div>`, {
    onMount(ov) {
      const refreshPreview = () => {
        ov.querySelector('#p-banner').style.cssText = bannerStyle({ banner_url: S.me.banner_url, accent });
        ov.querySelector('#p-ava').innerHTML = avatarHTML(S.me, 80);
        ov.querySelector('#p-status-preview').textContent = ov.querySelector('#p-status').value;
        ov.querySelector('[data-x=del-banner]').disabled = !S.me.banner_url;
      };
      ov.querySelector('#p-status').addEventListener('input', refreshPreview);
      ov.querySelector('#p-file').onchange = async (e) => {
        const file = e.target.files[0];
        if (!file) return;
        if (file.size > 2 * 1024 * 1024) { toast('Файл больше 2 МБ', 'error'); return; }
        const fd = new FormData();
        fd.append('avatar', file);
        try {
          const res = await apiUpload('/api/me/avatar', fd);
          S.me.avatar_url = res.avatar_url;
          refreshPreview();
          renderUserPanel();
          toast('Аватар обновлён', 'ok');
        } catch (err) { toast(err.message, 'error'); }
      };
      ov.querySelector('#p-banner-file').onchange = async (e) => {
        const file = e.target.files[0];
        if (!file) return;
        if (file.size > 2 * 1024 * 1024) { toast('Файл больше 2 МБ', 'error'); return; }
        const fd = new FormData();
        fd.append('banner', file);
        try {
          const res = await apiUpload('/api/me/banner', fd);
          S.me.banner_url = res.banner_url;
          refreshPreview();
          toast('Баннер обновлён', 'ok');
        } catch (err) { toast(err.message, 'error'); }
      };
      ov.querySelector('[data-x=del-banner]').onclick = async () => {
        try {
          await api('DELETE', '/api/me/banner');
          S.me.banner_url = '';
          refreshPreview();
          toast('Баннер убран', 'ok');
        } catch (err) { toast(err.message, 'error'); }
      };
      const setAccent = (c) => {
        accent = c;
        ov.querySelectorAll('.swatch').forEach((s) => s.classList.toggle('on', s.dataset.accent === c));
        if (c) ov.querySelector('#p-accent-custom').value = c;
        refreshPreview();
      };
      ov.querySelectorAll('.swatch').forEach((s) => { s.onclick = () => setAccent(s.dataset.accent); });
      ov.querySelector('#p-accent-custom').addEventListener('input', (e) => setAccent(e.target.value));
      const sndChk = ov.querySelector('#p-sound');
      const sndVol = ov.querySelector('#p-sound-vol');
      sndChk.onchange = () => { if (window.RautSound) { window.RautSound.setEnabled(sndChk.checked); renderUserPanel(); } };
      sndVol.oninput = () => { if (window.RautSound) window.RautSound.setVolume(Number(sndVol.value) / 100); };
      ov.querySelector('[data-x=sound-test]').onclick = () => { if (window.RautSound) window.RautSound.test(); };
      ov.querySelector('[data-x=save-profile]').onclick = async () => {
        try {
          const nu = await api('PATCH', '/api/me', {
            bio: ov.querySelector('#p-bio').value,
            status: ov.querySelector('#p-status').value,
            accent,
          });
          Object.assign(S.me, nu);
          cacheUser(S.me);
          renderUserPanel();
          refreshPreview();
          toast('Профиль сохранён', 'ok');
        } catch (e) { toast(e.message, 'error'); }
      };
      ov.querySelector('[data-x=save-name]').onclick = async () => {
        try {
          const nu = await api('PATCH', '/api/me', { username: ov.querySelector('#p-name').value.trim() });
          Object.assign(S.me, nu);
          renderUserPanel();
          ov.querySelector('#p-name-preview').innerHTML = esc(S.me.username) + ' ' + founderBadge(S.me);
          toast('Ник изменён', 'ok');
        } catch (e) { toast(e.message, 'error'); }
      };
      ov.querySelector('[data-x=save-pass]').onclick = async () => {
        try {
          await api('POST', '/api/me/password', {
            current_password: ov.querySelector('#p-cur').value,
            new_password: ov.querySelector('#p-new').value,
          });
          ov.querySelector('#p-cur').value = '';
          ov.querySelector('#p-new').value = '';
          toast('Пароль изменён', 'ok');
        } catch (e) { toast(e.message, 'error'); }
      };
      ov.querySelector('[data-x=export]').onclick = async () => {
        try {
          const res = await fetch('/api/me/export', { headers: { 'Authorization': 'Bearer ' + S.token } });
          if (!res.ok) throw new ApiError('Не удалось выгрузить данные', res.status);
          const blob = await res.blob();
          const a = document.createElement('a');
          a.href = URL.createObjectURL(blob);
          a.download = 'raut-my-data.json';
          a.click();
          URL.revokeObjectURL(a.href);
        } catch (e) { toast(e.message, 'error'); }
      };
      ov.querySelector('[data-x=logout]').onclick = () => {
        confirmModal('Выйти из аккаунта?', 'Сеанс на этом компьютере будет завершён. Для входа снова понадобятся ник и пароль.', async () => {
          closeModal();
          await doLogout();
        }, { yesLabel: 'Выйти' });
      };
      ov.querySelector('[data-x=delete-me]').onclick = () => {
        confirmModal('Удалить аккаунт?', 'Ник, пароль, аватар и оформление профиля будут стёрты, сообщения обезличены. Это действие необратимо.', async () => {
          await api('DELETE', '/api/me');
          closeModal();
          logoutLocal();
          toast('Аккаунт удалён', 'ok');
        }, { yesLabel: 'Удалить навсегда' });
      };
    },
  });
}

/* ---------- События WebSocket ---------- */

function setConnState(state) {
  S.connState = state;
  const b = $('#conn-banner');
  if (state === 'online') b.classList.add('hidden');
  else {
    b.classList.remove('hidden');
    b.textContent = state === 'reconnect' ? 'Соединение потеряно, переподключаемся…' : 'Нет соединения с сервером';
  }
}

function handleEvent(ev) {
  const d = ev.data;
  switch (ev.type) {
    case 'ready': {
      // Сливаем, а не затираем: /api/me содержит поля согласия (152-ФЗ).
      S.me = Object.assign({}, S.me, d.user);
      S.guilds = d.guilds || [];
      cacheUser(S.me);
      if (S.guildId && !S.guilds.some((g) => g.id === S.guildId)) { S.guildId = null; S.detail = null; }
      const firstServer = S.guilds.find((g) => g.kind !== 'dm');
      if (!S.guildId && firstServer) S.guildId = firstServer.id;
      renderRail();
      renderUserPanel();
      loadDMs().then(() => {
        renderRail();
        if (!S.guildId && S.dms.length) openDMHome();
      });
      if (S.guildId) loadGuild();
      else renderEmptyChat();
      if (S.pendingInvite) {
        const code = S.pendingInvite;
        S.pendingInvite = null;
        joinModal(code);
      }
      break;
    }
    case 'guild.joined': {
      if (d.kind === 'dm') { loadDMs().then(() => { renderRail(); if (S.dmMode) renderSidebar(); }); break; }
      if (!S.guilds.some((g) => g.id === d.id)) {
        S.guilds.push(d);
        renderRail();
        if (!S.guildId) selectGuild(d.id);
      }
      break;
    }
    case 'dm.new': {
      loadDMs().then(() => { renderRail(); if (S.dmMode) renderSidebar(); });
      toast('Новый личный диалог');
      snd('message');
      break;
    }
    case 'guild.left':
    case 'guild.deleted': {
      const gid = d.guild_id;
      S.guilds = S.guilds.filter((g) => g.id !== gid);
      S.unreadGuilds.delete(gid);
      if (S.guildId === gid) {
        S.guildId = S.guilds.length ? S.guilds[0].id : null;
        S.detail = null;
        S.channelId = null;
        S.messages = [];
        if (S.guildId) loadGuild();
        else { renderRail(); renderSidebar(); renderEmptyChat(); renderMembers(); }
      } else renderRail();
      if (ev.type === 'guild.left' && d.reason === 'kick') toast('Вас исключили с сервера', 'error');
      if (ev.type === 'guild.left' && d.reason === 'ban') toast('Вы заблокированы на сервере', 'error');
      if (ev.type === 'guild.deleted') toast('Сервер был удалён владельцем');
      break;
    }
    case 'guild.updated': {
      const g = S.guilds.find((x) => x.id === d.id);
      if (g) Object.assign(g, d);
      if (S.detail && S.detail.guild.id === d.id) S.detail.guild = d;
      renderRail();
      renderSidebar();
      break;
    }
    case 'channel.created': {
      if (S.detail && d.guild_id === S.guildId) {
        if (!S.detail.channels.some((c) => c.id === d.id)) S.detail.channels.push(d);
        renderSidebar();
      }
      break;
    }
    case 'channel.updated': {
      if (S.detail && d.guild_id === S.guildId) {
        const i = S.detail.channels.findIndex((c) => c.id === d.id);
        if (i >= 0) S.detail.channels[i] = d;
        renderSidebar();
        renderChatHeader();
        renderComposer();
      }
      break;
    }
    case 'channel.deleted': {
      delete S.voice[d.channel_id];
      if (S.detail && d.guild_id === S.guildId) {
        S.detail.channels = S.detail.channels.filter((c) => c.id !== d.channel_id);
        S.unreadChannels.delete(d.channel_id);
        if (S.channelId === d.channel_id) {
          const firstText = S.detail.channels.find((c) => c.kind !== 'voice');
          S.channelId = firstText ? firstText.id : null;
          loadMessages().then(() => { renderAll(); scrollToBottom(); });
        } else renderSidebar();
      }
      break;
    }
    case 'message.new': {
      cacheUser(d.author);
      const inActive = d.channel_id === S.channelId && d.guild_id === S.guildId;
      if (inActive) {
        appendMessage(d);
      } else {
        S.unreadChannels.add(d.channel_id);
        if (d.guild_id !== S.guildId) S.unreadGuilds.add(d.guild_id);
        renderSidebar();
        renderRail();
      }
      // Звук — только чужие сообщения и только если канал не открыт прямо сейчас
      // (или окно свёрнуто): чтобы не шуметь, пока вы читаете этот канал.
      if (d.author && S.me && d.author.id !== S.me.id && (!inActive || document.hidden)) snd('message');
      break;
    }
    case 'message.delete': {
      if (d.channel_id === S.channelId) removeMessageLocal(d.message_id);
      break;
    }
    case 'member.joined': {
      if (S.detail && d.guild_id === S.guildId) {
        cacheUser(d.member.user);
        if (!S.detail.members.some((m) => m.user.id === d.member.user.id)) S.detail.members.push(d.member);
        renderMembers();
      }
      break;
    }
    case 'member.left': {
      if (S.detail && d.guild_id === S.guildId) {
        S.detail.members = S.detail.members.filter((m) => m.user.id !== d.user_id);
        renderMembers();
      }
      break;
    }
    case 'member.updated': {
      if (S.detail && d.guild_id === S.guildId) {
        const i = S.detail.members.findIndex((m) => m.user.id === d.member.user.id);
        if (i >= 0) S.detail.members[i] = d.member;
        cacheUser(d.member.user);
        renderMembers();
        renderMessages();
        if (S.me && d.member.user.id === S.me.id) {
          loadGuild();
        }
      }
      break;
    }
    case 'presence': {
      if (S.detail && d.guild_id === S.guildId) {
        const m = memberById(d.user_id);
        if (m) { m.online = d.online; renderMembers(); }
      }
      const dm = S.dms.find((x) => x.partner && x.partner.id === d.user_id);
      if (dm) { dm.online = d.online; if (S.dmMode) { renderSidebar(); renderChatHeader(); } }
      if (window.RautCall) window.RautCall.onPresence(d);
      break;
    }
    case 'user.updated': {
      cacheUser(d);
      if (S.me && d.id === S.me.id) {
        Object.assign(S.me, d);
        renderUserPanel();
      }
      if (S.detail) {
        const m = memberById(d.id);
        if (m) m.user = d;
        renderMembers();
        renderMessages();
      }
      break;
    }
    case 'typing': {
      if (S.me && d.user_id === S.me.id) break;
      let map = S.typing.get(d.channel_id);
      if (!map) { map = new Map(); S.typing.set(d.channel_id, map); }
      map.set(d.user_id, Date.now() + 5000);
      if (d.channel_id === S.channelId) renderTyping();
      break;
    }
    case 'call': {
      if (window.RautCall) window.RautCall.handleEvent(d);
      break;
    }
    case 'voice': {
      if (window.RautVoice) window.RautVoice.handleEvent(d);
      break;
    }
    case 'voice.updated': {
      if (d.participants && d.participants.length) S.voice[d.channel_id] = d.participants;
      else delete S.voice[d.channel_id];
      renderSidebar();
      break;
    }
    case 'role.created':
    case 'role.updated': {
      if (S.detail && d.guild_id === S.guildId) {
        const i = S.detail.roles.findIndex((r) => r.id === d.role.id);
        if (i >= 0) S.detail.roles[i] = d.role;
        else S.detail.roles.push(d.role);
        renderMembers();
        renderMessages();
      }
      break;
    }
    case 'role.deleted': {
      if (S.detail && d.guild_id === S.guildId) {
        S.detail.roles = S.detail.roles.filter((r) => r.id !== d.role_id);
        for (const m of S.detail.members) m.role_ids = m.role_ids.filter((id) => id !== d.role_id);
        renderMembers();
        renderMessages();
      }
      break;
    }
  }
}

/* ---------- Глобальные обработчики ---------- */

document.addEventListener('click', async (e) => {
  const t = e.target instanceof Element ? e.target : null;
  if (!t) return;
  const actionEl = t.closest('[data-action]');
  if (actionEl) {
    const a = actionEl.dataset.action;
    if (a === 'new-guild') newGuildModal();
    else if (a === 'dm-home') openDMHome();
    else if (a === 'add-friend') addFriendModal();
    else if (a === 'join-guild') joinModal(S.pendingInvite || '');
    else if (a === 'invite') inviteModal();
    else if (a === 'settings') settingsModal('overview');
    else if (a === 'new-channel') channelModal(null, 'text');
    else if (a === 'new-voice') channelModal(null, 'voice');
    else if (a === 'rename-channel') channelModal(activeChannel());
    else if (a === 'delete-channel') {
      const c = activeChannel();
      if (c) confirmModal('Удалить канал?', `Канал #${c.name} и все его сообщения будут удалены безвозвратно.`, async () => {
        await api('DELETE', '/api/channels/' + c.id);
        closeModal();
        toast('Канал удалён', 'ok');
      }, { yesLabel: 'Удалить' });
    }
    else if (a === 'profile') profileModal();
    else if (a === 'toggle-sound') {
      if (window.RautSound) { window.RautSound.setEnabled(!window.RautSound.enabled); renderUserPanel(); }
    }
    else if (a === 'logout') doLogout();
    else if (a === 'load-more') loadOlder();
    else if (a === 'toggle-members') {
      S.membersOpen = !S.membersOpen;
      renderMembers();
      renderChatHeader();
    }
    return;
  }
  const dmEl = t.closest('[data-dm]');
  if (dmEl) { selectDM(Number(dmEl.dataset.dm)); return; }
  const guildEl = t.closest('[data-guild]');
  if (guildEl) { selectGuild(Number(guildEl.dataset.guild)); return; }
  const chEdit = t.closest('[data-edit-channel]');
  if (chEdit) {
    e.stopPropagation();
    const c = S.detail.channels.find((x) => x.id === Number(chEdit.dataset.editChannel));
    if (c) channelModal(c);
    return;
  }
  const voiceEl = t.closest('[data-voice]');
  if (voiceEl) {
    const c = S.detail.channels.find((x) => x.id === Number(voiceEl.dataset.voice));
    if (c && window.RautVoice) window.RautVoice.join(c.id, c.name);
    return;
  }
  const chEl = t.closest('[data-channel]');
  if (chEl) { selectChannel(Number(chEl.dataset.channel)); return; }
  const delMsg = t.closest('.msg-del');
  if (delMsg) {
    const id = Number(delMsg.closest('.msg').dataset.id);
    confirmModal('Удалить сообщение?', 'Сообщение будет удалено для всех участников.', async () => {
      await api('DELETE', '/api/messages/' + id);
      removeMessageLocal(id);
      closeModal();
    }, { yesLabel: 'Удалить' });
    return;
  }
  const userEl = t.closest('[data-user]');
  if (userEl && S.detail) { memberModal(Number(userEl.dataset.user)); return; }
});

document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') closeModal();
});

/* Периодическая уборка индикаторов «печатает» и проверка мута. */
setInterval(() => {
  const now = Date.now();
  let changed = false;
  for (const [ch, map] of S.typing) {
    for (const [uid, exp] of map) {
      if (exp < now) { map.delete(uid); changed = true; }
    }
    if (map.size === 0) S.typing.delete(ch);
  }
  if (changed) renderTyping();
  const me = myMember();
  if (me && me.muted_until && me.muted_until < now && $('#composer-wrap .mute-note')) {
    me.muted_until = 0;
    renderComposer();
  }
}, 1000);

/* ---------- Старт ---------- */
boot();
