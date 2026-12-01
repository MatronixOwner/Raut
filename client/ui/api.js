/* Raut — клиент API: REST + WebSocket. Без внешних библиотек. */
'use strict';

const PERMS = {
  VIEW: 1, SEND: 2, MANAGE_MESSAGES: 4, MANAGE_CHANNELS: 8,
  KICK: 16, BAN: 32, MUTE: 64, MANAGE_ROLES: 128, ADMIN: 256,
};

const PERM_LABELS = [
  [PERMS.VIEW, 'Просмотр каналов'],
  [PERMS.SEND, 'Отправка сообщений'],
  [PERMS.MANAGE_MESSAGES, 'Удаление чужих сообщений'],
  [PERMS.MANAGE_CHANNELS, 'Управление каналами'],
  [PERMS.KICK, 'Кик участников'],
  [PERMS.BAN, 'Бан участников'],
  [PERMS.MUTE, 'Мут участников'],
  [PERMS.MANAGE_ROLES, 'Управление ролями'],
  [PERMS.ADMIN, 'Администратор (все права)'],
];

const S = {
  token: localStorage.getItem('raut_token') || '',
  me: null,
  guilds: [],
  guildId: null,
  detail: null,          // {guild, channels, roles, members, my_permissions}
  channelId: null,
  messages: [],
  hasMore: false,
  users: new Map(),
  ws: null,
  wsRetry: 0,
  wsTimer: null,
  connState: 'offline',
  unreadChannels: new Set(),
  unreadGuilds: new Set(),
  membersOpen: false,    // выдвижная панель участников
  typing: new Map(),     // channelId -> Map(userId -> expires)
  pendingInvite: null,
  lastTypingSent: 0,
  voice: {},             // channelId -> участники голосовой комнаты
  dms: [],               // список личных диалогов [{id, partner, online}]
  dmMode: false,         // открыт ли раздел «Личные сообщения»
};

class ApiError extends Error {
  constructor(message, status) { super(message); this.status = status; }
}

async function api(method, path, body) {
  const opts = { method, headers: {} };
  if (S.token) opts.headers['Authorization'] = 'Bearer ' + S.token;
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  let res;
  try {
    res = await fetch(path, opts);
  } catch (e) {
    throw new ApiError('Сервер недоступен. Проверьте, что Raut запущен.', 0);
  }
  let data = null;
  try { data = await res.json(); } catch (e) { /* пустое тело */ }
  if (!res.ok) {
    if (res.status === 401 && S.token && !path.startsWith('/api/auth/')) {
      logoutLocal();
      throw new ApiError('Сессия истекла — войдите заново', 401);
    }
    throw new ApiError((data && data.error) || ('Ошибка ' + res.status), res.status);
  }
  return data;
}

async function apiUpload(path, formData) {
  const res = await fetch(path, {
    method: 'POST',
    headers: { 'Authorization': 'Bearer ' + S.token },
    body: formData,
  });
  const data = await res.json().catch(() => null);
  if (!res.ok) throw new ApiError((data && data.error) || ('Ошибка ' + res.status), res.status);
  return data;
}

function wsConnect() {
  if (!S.token) return;
  if (S.wsTimer) { clearTimeout(S.wsTimer); S.wsTimer = null; }
  if (S.ws) { try { S.ws.onclose = null; S.ws.close(); } catch (e) {} }
  const proto = location.protocol === 'https:' ? 'wss://' : 'ws://';
  const ws = new WebSocket(proto + location.host + '/api/ws?token=' + encodeURIComponent(S.token));
  S.ws = ws;
  ws.onopen = () => { S.wsRetry = 0; setConnState('online'); };
  ws.onmessage = (e) => {
    try { handleEvent(JSON.parse(e.data)); } catch (err) { console.error('событие:', err); }
  };
  ws.onclose = () => {
    if (!S.token) return;
    // Соединение потеряно — голосовая комната без сигнализации жить не может.
    if (window.RautVoice && window.RautVoice.active()) window.RautVoice.leave();
    setConnState('reconnect');
    const delay = Math.min(15000, 1000 * Math.pow(2, S.wsRetry++));
    S.wsTimer = setTimeout(wsConnect, delay);
  };
  ws.onerror = () => { try { ws.close(); } catch (e) {} };
}

function wsClose() {
  if (S.wsTimer) { clearTimeout(S.wsTimer); S.wsTimer = null; }
  if (S.ws) { try { S.ws.onclose = null; S.ws.close(); } catch (e) {} S.ws = null; }
  setConnState('offline');
}

function wsSend(obj) {
  if (S.ws && S.ws.readyState === WebSocket.OPEN) {
    S.ws.send(JSON.stringify(obj));
  }
}

function logoutLocal() {
  localStorage.removeItem('raut_token');
  S.token = '';
  S.me = null;
  S.guilds = [];
  S.guildId = null;
  S.detail = null;
  S.channelId = null;
  S.messages = [];
  S.unreadChannels.clear();
  S.unreadGuilds.clear();
  S.typing.clear();
  S.voice = {};
  if (window.RautVoice && window.RautVoice.active()) window.RautVoice.leave();
  wsClose();
  if (typeof renderAuth === 'function') renderAuth('login');
}
