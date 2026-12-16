/* YuMusic 3.0 — API 客户端与曲库数据缓存（真实后端 /api） */
window.YM = window.YM || {};

YM.device = (function () {
  const KEY = 'yumusic.device';
  function load() {
    try {
      const raw = localStorage.getItem(KEY);
      if (raw) { const d = JSON.parse(raw); if (d && d.id) return d; }
    } catch (e) { }
    const ua = navigator.userAgent || '';
    const mobile = /iPhone|iPad|iPod|Android/i.test(ua);
    const d = {
      id: 'dev-' + Math.random().toString(36).slice(2, 10) + Date.now().toString(36).slice(-4),
      name: mobile ? (/iPhone|iPad|iPod/i.test(ua) ? 'iPhone / iPad' : 'Android 手机') : '电脑浏览器',
      kind: mobile ? 'mobile' : 'desktop'
    };
    try { localStorage.setItem(KEY, JSON.stringify(d)); } catch (e) { }
    return d;
  }
  let d = load();
  return {
    get id() { return d.id; },
    get info() { return d; },
    rename(name) { d.name = name || d.name; try { localStorage.setItem(KEY, JSON.stringify(d)); } catch (e) { } }
  };
})();

YM.api = (function () {
  async function request(method, url, body) {
    const headers = { 'X-YM-CSRF': '1', 'X-YM-Device': YM.device.id };
    const opts = { method, headers, credentials: 'same-origin' };
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    let res;
    try {
      res = await fetch(url, opts);
    } catch (e) {
      const err = new Error('无法连接服务器，请检查网络');
      err.code = 'network';
      throw err;
    }
    let data = null;
    const text = await res.text();
    if (text) { try { data = JSON.parse(text); } catch (e) { data = null; } }
    if (!res.ok) {
      if (res.status === 401) {
        try { window.dispatchEvent(new CustomEvent('ym:unauthorized')); } catch (e) { }
      }
      const info = data && data.error ? data.error : {};
      const err = new Error(info.message || ('请求失败（' + res.status + '）'));
      err.status = res.status;
      err.code = info.code || '';
      throw err;
    }
    return data;
  }
  return {
    get: (url) => request('GET', url),
    post: (url, body) => request('POST', url, body === undefined ? {} : body),
    put: (url, body) => request('PUT', url, body === undefined ? {} : body),
    patch: (url, body) => request('PATCH', url, body === undefined ? {} : body),
    del: (url) => request('DELETE', url)
  };
})();

YM.data = (function () {
  const D = {
    tracks: [], byId: {}, albums: [], albumById: {}, artists: [], artistById: [],
    lyrics: {}, loaded: false, settings: {}, version: '', cache: null
  };

  D.apply = function (boot) {
    D.tracks = boot.tracks || [];
    D.albums = boot.albums || [];
    D.artists = boot.artists || [];
    D.settings = boot.settings || {};
    D.version = boot.version || '';
    D.cache = boot.cache || null;
    D.byId = {};
    D.tracks.forEach(t => { D.byId[t.id] = t; });
    D.albumById = {};
    D.albums.forEach(a => { D.albumById[a.id] = a; });
    D.artistById = {};
    D.artists.forEach(a => { D.artistById[a.id] = a; });
    D.loaded = true;
  };

  D.setLyrics = function (trackId, content) {
    D.lyrics[trackId] = content || '';
  };

  return D;
})();
