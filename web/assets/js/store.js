/* YuMusic 3.0 — 状态层：曲库缓存 + 用户数据（歌单/喜欢/历史/进度/偏好），全部写入后端 SQLite */
window.YM = window.YM || {};

YM.store = (function () {
  const D = YM.data;
  const api = YM.api;
  const subs = new Set();

  const state = {
    user: { id: 0, username: '', name: '', role: 'user' },
    prefs: { theme: 'system', quality: 'auto', prefetch: true, cacheLimit: 4, volume: 0.8, muted: false, offsets: {} },
    liked: [],
    playlists: [],
    history: [],
    progress: { trackId: '', position: 0, queue: [], index: 0, mode: 'order', ctxLabel: '', updatedAt: 0 },
    devices: [],
    cache: null
  };
  Object.defineProperty(state, 'offsets', { get() { return state.prefs.offsets; }, enumerable: true });

  function emit() { subs.forEach(fn => { try { fn(); } catch (e) { console.error(e); } }); }
  function toastErr(e) { if (YM.ui) YM.ui.toast((e && e.message) || '操作失败', { kind: 'warn' }); }

  function applyBootstrap(boot) {
    D.apply(boot);
    state.user = boot.user || state.user;
    const prefs = Object.assign({}, boot.prefs || {});
    if (!prefs.offsets) prefs.offsets = {};
    state.prefs = prefs;
    state.liked = (boot.liked || []).slice();
    state.playlists = (boot.playlists || []).slice();
    state.history = (boot.history || []).slice();
    const prog = boot.progress || {};
    state.progress = {
      trackId: prog.trackId || '', position: prog.position || 0, queue: (prog.queue || []).slice(),
      index: prog.index || 0, mode: prog.mode || 'order', ctxLabel: prog.ctxLabel || '', updatedAt: prog.updatedAt || 0
    };
    state.devices = (boot.devices || []).slice();
    state.cache = boot.cache || null;
  }

  /* ---------- 查询 ---------- */
  const track = (id) => D.byId[id];
  const album = (id) => D.albumById[id];
  const artist = (id) => D.artistById[id];
  const playlist = (id) => state.playlists.find(p => p.id === id);

  function isLiked(id) { return state.liked.indexOf(id) >= 0; }
  function likedTracks() { return state.liked.map(track).filter(Boolean); }
  function likedCount() { return state.liked.length; }

  function playlistTracks(pl) { return (pl.trackIds || []).map(track).filter(Boolean); }
  function playlistDuration(pl) { return playlistTracks(pl).reduce((n, t) => n + t.duration, 0); }
  function albumDuration(al) { return al.trackIds.reduce((n, id) => n + (track(id) ? track(id).duration : 0), 0); }
  function artistAlbums(aid) { return D.albums.filter(a => a.artistId === aid); }
  function artistTracks(aid) { return D.tracks.filter(t => t.artistId === aid); }
  function playlistCoverAlbums(pl) {
    if (pl.cover && pl.cover.type === 'album') return [album(pl.cover.albumId)].filter(Boolean);
    if (pl.cover && pl.cover.type === 'mosaic') return (pl.cover.albumIds || []).map(album).filter(Boolean);
    return [];
  }
  function totalDuration(list) { return list.reduce((n, t) => n + t.duration, 0); }

  function sortTracks(list, sort) {
    const out = list.slice();
    if (sort === 'title') out.sort((a, b) => a.title.localeCompare(b.title, 'zh-Hans-CN'));
    else if (sort === 'album') out.sort((a, b) => (String(a.albumId).padStart(8, '0') + String(a.no).padStart(3, '0')).localeCompare(String(b.albumId).padStart(8, '0') + String(b.no).padStart(3, '0')));
    else out.sort((a, b) => (b.added.localeCompare(a.added)) || String(a.albumId).localeCompare(String(b.albumId)) || (a.no - b.no));
    return out;
  }

  const norm = (s) => String(s || '').toLowerCase().replace(/\s+/g, ' ').trim();

  function search(q) {
    const n = norm(q);
    if (!n) return { tracks: [], albums: [], artists: [], playlists: [], folders: [], empty: true };
    const hit = (s) => norm(s).indexOf(n) >= 0;
    const tracks = D.tracks.filter(t => hit(t.title) || hit(t.artist) || hit(t.album));
    const albums = D.albums.filter(a => hit(a.title) || hit(a.artist));
    const artists = D.artists.filter(a => hit(a.name) || hit(a.genre));
    const playlists = state.playlists.filter(p => hit(p.name) || hit(p.desc || ''));
    const folders = [];
    const seen = new Set();
    D.tracks.forEach(t => {
      const parts = t.path.split('/').filter(Boolean);
      for (let i = 1; i < parts.length - 1; i++) {
        const p = '/' + parts.slice(0, i + 1).join('/');
        if (!seen.has(p) && hit(parts[i])) { seen.add(p); folders.push({ name: parts[i], path: p }); }
      }
    });
    return { tracks, albums, artists, playlists, folders, empty: false, total: tracks.length + albums.length + artists.length + playlists.length + folders.length };
  }

  function folderTree() {
    const root = { name: '音乐', path: '/音乐', children: [], trackIds: [] };
    D.tracks.forEach(t => {
      const parts = t.path.split('/').filter(Boolean);
      let node = root;
      for (let i = 1; i < parts.length - 1; i++) {
        let child = node.children.find(c => c.name === parts[i]);
        if (!child) {
          child = { name: parts[i], path: '/' + parts.slice(0, i + 1).join('/'), children: [], trackIds: [] };
          node.children.push(child);
        }
        node = child;
      }
      node.trackIds.push(t.id);
    });
    const count = (n) => n.trackIds.length + n.children.reduce((s, c) => s + count(c), 0);
    const walk = (n) => { n.count = count(n); n.children.forEach(walk); };
    walk(root);
    return root;
  }
  function findFolder(path) {
    const root = folderTree();
    if (path === root.path) return root;
    let cur = root;
    const parts = path.split('/').filter(Boolean).slice(1);
    for (const p of parts) {
      cur = cur && cur.children.find(c => c.name === p);
    }
    return cur || null;
  }

  /* ---------- 喜欢 ---------- */
  function toggleLike(id) {
    const i = state.liked.indexOf(id);
    const on = i < 0;
    if (on) state.liked.unshift(id); else state.liked.splice(i, 1);
    emit();
    return (on ? api.post('/api/likes/' + encodeURIComponent(id)) : api.del('/api/likes/' + encodeURIComponent(id)))
      .then(() => on)
      .catch((e) => {
        if (on) { const k = state.liked.indexOf(id); if (k >= 0) state.liked.splice(k, 1); }
        else state.liked.unshift(id);
        emit(); toastErr(e);
        return !on;
      });
  }
  function setLiked(id, on) {
    if (isLiked(id) === !!on) return Promise.resolve(!!on);
    return toggleLike(id);
  }

  /* ---------- 历史 ---------- */
  function recordPlay(id) {
    const i = state.history.findIndex(h => h.trackId === id);
    if (i >= 0) state.history.splice(i, 1);
    state.history.unshift({ trackId: id, at: Date.now() });
    if (state.history.length > 200) state.history.length = 200;
    const t = track(id);
    if (t) t.plays = (t.plays || 0) + 1;
    emit();
    api.post('/api/history', { trackId: id }).catch(() => { });
  }
  function removeHistory(id) {
    state.history = state.history.filter(h => h.trackId !== id);
    emit();
    return api.del('/api/history/' + encodeURIComponent(id)).catch(toastErr);
  }
  function clearHistory() {
    state.history = [];
    emit();
    return api.del('/api/history').catch(toastErr);
  }

  /* ---------- 歌单 ---------- */
  function replacePlaylist(pl) {
    const i = state.playlists.findIndex(p => p.id === pl.id);
    if (i >= 0) state.playlists[i] = pl; else state.playlists.unshift(pl);
    emit();
  }

  function createPlaylist(name, trackIds) {
    return api.post('/api/playlists', { name })
      .then(pl => {
        state.playlists.unshift(pl);
        emit();
        if (trackIds && trackIds.length) return addToPlaylist(pl.id, trackIds).then(() => pl);
        return pl;
      })
      .catch(e => { toastErr(e); return null; });
  }
  function renamePlaylist(id, name) {
    return api.patch('/api/playlists/' + encodeURIComponent(id), { name }).then(pl => { replacePlaylist(pl); return pl; }).catch(e => { toastErr(e); return null; });
  }
  function setPlaylistDesc(id, desc) {
    return api.patch('/api/playlists/' + encodeURIComponent(id), { desc }).then(pl => { replacePlaylist(pl); return pl; }).catch(e => { toastErr(e); return null; });
  }
  function deletePlaylist(id) {
    return api.del('/api/playlists/' + encodeURIComponent(id)).then(() => {
      state.playlists = state.playlists.filter(p => p.id !== id);
      emit(); return true;
    }).catch(e => { toastErr(e); return false; });
  }
  function setPlaylistCover(id, cover) {
    return api.patch('/api/playlists/' + encodeURIComponent(id), { cover }).then(pl => { replacePlaylist(pl); return pl; }).catch(e => { toastErr(e); return null; });
  }
  function addToPlaylist(plId, ids) {
    return api.post('/api/playlists/' + encodeURIComponent(plId) + '/tracks', { ids }).then(res => {
      if (res.playlist) replacePlaylist(res.playlist);
      return { added: res.added, dup: res.dup };
    }).catch(e => { toastErr(e); return { added: 0, dup: 0, error: true }; });
  }
  function removeFromPlaylist(plId, trackId) {
    const pl = playlist(plId);
    if (pl) { pl.trackIds = pl.trackIds.filter(id => id !== trackId); emit(); }
    return api.del('/api/playlists/' + encodeURIComponent(plId) + '/tracks/' + encodeURIComponent(trackId)).catch(e => { toastErr(e); });
  }
  function reorderPlaylist(plId, from, to) {
    const pl = playlist(plId);
    if (!pl || from === to || from < 0 || to < 0 || from >= pl.trackIds.length || to >= pl.trackIds.length) return Promise.resolve();
    const [m] = pl.trackIds.splice(from, 1);
    pl.trackIds.splice(to, 0, m);
    emit();
    return api.put('/api/playlists/' + encodeURIComponent(plId) + '/order', { ids: pl.trackIds.slice() }).then(updated => { if (updated) replacePlaylist(updated); }).catch(e => { toastErr(e); });
  }

  /* ---------- 偏好 ---------- */
  let prefTimer = null, pendingPrefs = {};
  function setPrefs(patch) {
    Object.assign(state.prefs, patch);
    if (patch.offsets) state.prefs.offsets = state.prefs.offsets || {};
    Object.assign(pendingPrefs, patch);
    emit();
    clearTimeout(prefTimer);
    prefTimer = setTimeout(flushPrefs, 200);
    return Promise.resolve();
  }
  function flushPrefs() {
    clearTimeout(prefTimer);
    prefTimer = null;
    if (!Object.keys(pendingPrefs).length) return;
    const body = pendingPrefs;
    pendingPrefs = {};
    api.put('/api/prefs', body).catch(() => { });
  }
  function save() { flushPrefs(); }

  /* ---------- 进度 ---------- */
  let progTimer = null, progDirty = false;
  function progressPayload() {
    const p = state.progress;
    return {
      deviceId: YM.device.id, deviceName: YM.device.info.name, deviceKind: YM.device.info.kind,
      trackId: p.trackId || '', position: p.position || 0, queue: p.queue || [], index: p.index || 0,
      mode: p.mode || 'order', ctxLabel: p.ctxLabel || ''
    };
  }
  function setProgress(p) {
    state.progress = Object.assign({}, state.progress, p, { updatedAt: Date.now() });
    progDirty = true;
    clearTimeout(progTimer);
    progTimer = setTimeout(flushProgress, 1500);
  }
  function flushProgress() {
    clearTimeout(progTimer);
    progTimer = null;
    if (!progDirty) return;
    progDirty = false;
    const payload = progressPayload();
    api.put('/api/progress', payload).catch(() => { });
  }
  function flushProgressBeacon() {
    if (!progDirty) return;
    progDirty = false;
    const payload = progressPayload();
    try {
      fetch('api/progress', {
        method: 'PUT', keepalive: true, credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', 'X-YM-CSRF': '1', 'X-YM-Device': YM.device.id },
        body: JSON.stringify(payload)
      });
    } catch (e) { }
  }
  function applyDevice(deviceId) {
    return api.post('/api/progress/take', { deviceId: YM.device.id, fromDeviceId: deviceId })
      .then(res => {
        const p = res.progress || {};
        state.progress = {
          trackId: p.trackId || '', position: p.position || 0, queue: (p.queue || []).slice(),
          index: p.index || 0, mode: p.mode || 'order', ctxLabel: p.ctxLabel || '', updatedAt: p.updatedAt || 0
        };
        if (res.devices) state.devices = res.devices;
        emit();
        return true;
      })
      .catch(e => { toastErr(e); return false; });
  }
  function touchDevice() { }
  function updateCache(stats) { if (stats) { state.cache = stats; emit(); } }
  function logout() { flushPrefs(); flushProgress(); return api.post('/api/auth/logout').catch(() => { }); }

  function subscribe(fn) { subs.add(fn); return () => subs.delete(fn); }

  return {
    state, applyBootstrap, track, album, artist, playlist, playlistTracks, playlistDuration, playlistCoverAlbums,
    albumDuration, artistAlbums, artistTracks, totalDuration, sortTracks, search, folderTree, findFolder,
    isLiked, likedTracks, likedCount, toggleLike, setLiked,
    recordPlay, removeHistory, clearHistory,
    createPlaylist, renamePlaylist, setPlaylistDesc, deletePlaylist, setPlaylistCover, addToPlaylist, removeFromPlaylist, reorderPlaylist,
    setPrefs, save, setProgress, flushProgress, flushProgressBeacon, applyDevice, touchDevice, updateCache, logout,
    subscribe, emit, norm
  };
})();
