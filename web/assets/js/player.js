/* YuMusic 3.0 — 真实音频播放引擎（HTMLAudioElement + 后端流式/转码接口 + Media Session） */
window.YM = window.YM || {};

YM.player = (function () {
  const store = YM.store;
  const D = YM.data;
  const api = YM.api;
  const art = YM.art;

  const audio = new Audio();
  audio.preload = 'auto';

  const p = {
    trackId: null, queue: [], index: -1, mode: 'order', ctxLabel: '',
    playing: false, position: 0, duration: 0, volume: 0.8, muted: false,
    stage: 'idle', stageText: '', stageDetail: '', error: null, slow: false,
    shuffleOrder: [], shufflePos: 0, failStreak: 0, prefetched: new Set(), needsTap: false
  };

  const changeSubs = new Set(), tickSubs = new Set();
  let req = 0, timers = [], tickTimer = null, savedAt = 0, recordedFor = null;

  function onChange(fn) { changeSubs.add(fn); return () => changeSubs.delete(fn); }
  function onTick(fn) { tickSubs.add(fn); return () => tickSubs.delete(fn); }
  function emitChange() { changeSubs.forEach(fn => fn()); }
  function emitTick() { tickSubs.forEach(fn => fn()); }
  function clearTimers() { timers.forEach(clearTimeout); timers = []; }
  function later(ms, fn) { const id = setTimeout(fn, ms); timers.push(id); return id; }

  const track = (id) => D.byId[id];
  const DIRECT = { mp3: 1, flac: 1, wav: 1, m4a: 1, aac: 1, alac: 1, ogg: 1, opus: 1, aiff: 1, aif: 1 };

  function needsTranscode(t) {
    const q = store.state.prefs.quality || 'auto';
    const ext = String(t.ext || '').toLowerCase();
    if (q === 'original') return false;
    if (q === 'compatible') return ext !== 'mp3';
    return !DIRECT[ext];
  }

  function fail(message, hint, code) {
    p.playing = false;
    stopTicker();
    p.stage = 'error'; p.stageText = ''; p.error = { message, hint: hint || '', code: code || 'error' };
    p.slow = false; p.failStreak++;
    updateMediaSession();
    emitChange();
  }

  /* 预取下一首（同一首直接可播时提前拉取开头，缩短切歌等待） */
  let preAudio = null, preId = null;
  function prefetchNext() {
    if (!store.state.prefs.prefetch) return;
    const ni = nextIndex();
    if (ni < 0) return;
    const id = p.queue[ni];
    if (!id || id === preId || id === p.trackId) return;
    const t = track(id);
    if (!t || needsTranscode(t)) return;
    if (preAudio) { try { preAudio.removeAttribute('src'); preAudio.load(); } catch (e) { } }
    preId = id;
    preAudio = new Audio();
    preAudio.preload = 'auto';
    preAudio.muted = true;
    preAudio.src = 'api/tracks/' + encodeURIComponent(id) + '/stream';
    try { preAudio.load(); } catch (e) { }
    p.prefetched.add(id);
  }

  function startTicker() {
    if (tickTimer) return;
    tickTimer = setInterval(() => {
      if (!p.playing) return;
      p.position = audio.currentTime || 0;
      if (isFinite(audio.duration) && audio.duration > 0) p.duration = audio.duration;
      emitTick();
      if (Date.now() - savedAt > 10000) saveProgress();
    }, 250);
  }
  function stopTicker() { if (tickTimer) { clearInterval(tickTimer); tickTimer = null; } }

  function loadLyrics(t) {
    if (D.lyrics[t.id] != null) return;
    api.get('/api/tracks/' + encodeURIComponent(t.id) + '/lyrics')
      .then(res => { if (p.trackId === t.id) { D.setLyrics(t.id, res.content || ''); emitChange(); } })
      .catch(() => { if (p.trackId === t.id) { D.setLyrics(t.id, ''); emitChange(); } });
  }

  function safePlay(my) {
    let pr;
    try { pr = audio.play(); } catch (e) { fail('无法开始播放', '请轻点播放按钮重试', 'play_failed'); return; }
    if (pr && pr.catch) {
      pr.catch(err => {
        if (my !== req) return;
        const name = err && err.name;
        if (name === 'AbortError') return;
        if (name === 'NotAllowedError') {
          p.needsTap = true; p.playing = false; p.stage = 'paused'; p.stageText = '';
          emitChange();
          return;
        }
        if (name === 'NotSupportedError') {
          fail('当前格式无法播放', '可在设置中切换音质策略后重试', 'not_supported');
          return;
        }
        fail('无法开始播放', '请轻点播放按钮重试', 'play_failed');
      });
    }
  }

  /* 加载并播放某首曲目。direct 模式在用户手势内同步设置 src 并调用 play()，避免 iOS 丢失手势授权。 */
  function load(trackId, startAt, autoplay) {
    const t = track(trackId);
    if (!t) return;
    const my = ++req;
    clearTimers(); stopTicker();
    p.error = null; p.slow = false; p.needsTap = false; p.stageDetail = '';
    p.trackId = trackId;
    p.position = Math.max(0, startAt || 0);
    p.duration = t.duration || 0;
    p.playing = false;
    recordedFor = null;
    audio.pause();
    try { audio.removeAttribute('src'); audio.load(); } catch (e) { }
    loadLyrics(t);

    const transcode = needsTranscode(t);
    if (!transcode) {
      p.stage = t.source === 'webdav' ? 'connecting' : 'loading';
      p.stageText = t.source === 'webdav' ? '正在连接曲库' : '正在加载';
      if (p.position > 0.5) { const onMeta = () => { try { audio.currentTime = p.position; } catch (e) { } audio.removeEventListener('loadedmetadata', onMeta); }; audio.addEventListener('loadedmetadata', onMeta); }
      audio.src = 'api/tracks/' + encodeURIComponent(trackId) + '/stream';
      audio.load();
      emitChange();
      scheduleSlowTimers(my, t);
      if (autoplay) safePlay(my);
      return;
    }
    p.stage = 'reading'; p.stageText = '正在读取文件';
    emitChange();
    scheduleSlowTimers(my, t);
    api.get('/api/tracks/' + encodeURIComponent(trackId) + '/audio?quality=' + encodeURIComponent(store.state.prefs.quality || 'auto'))
      .then(res => {
        if (my !== req) return;
        if (!res.available) { fail('曲目暂时不可用', '文件可能已被移动或曲源离线，可重新扫描曲源', 'unavailable'); return; }
        p.stage = 'transcode'; p.stageText = '正在准备兼容版本'; p.stageDetail = '首次播放需要转换，完成后会缓存';
        emitChange();
        if (p.position > 0.5) { const onMeta = () => { try { audio.currentTime = p.position; } catch (e) { } audio.removeEventListener('loadedmetadata', onMeta); }; audio.addEventListener('loadedmetadata', onMeta); }
        audio.src = res.url;
        audio.load();
        if (autoplay) safePlay(my);
      })
      .catch(err => {
        if (my !== req) return;
        const hint = err.code === 'transcode_disabled' ? '该曲源未开启转码，可在设置中切换音质策略或联系管理员' : '请检查曲源连接后重试';
        fail(err.message || '无法准备音频', hint, err.code || 'load_failed');
      });
  }

  function scheduleSlowTimers(my, t) {
    later(4000, () => {
      if (my !== req || p.playing) return;
      p.slow = true;
      p.stageDetail = p.stage === 'transcode' ? p.stageDetail : (t.source === 'webdav' ? '分段读取，边收边播' : '正在等待音频数据');
      emitChange();
    });
    later(12000, () => { if (my !== req || p.playing) return; p.slow = true; emitChange(); });
    later(25000, () => {
      if (my !== req || p.playing) return;
      fail('等待超时，已结束本次等待', '25 秒内没有进展，可以重试或换一首', 'timeout');
    });
  }

  /* ---------- 音频事件 ---------- */
  audio.addEventListener('loadedmetadata', () => {
    if (isFinite(audio.duration) && audio.duration > 0) { p.duration = audio.duration; emitTick(); }
  });
  audio.addEventListener('durationchange', () => {
    if (isFinite(audio.duration) && audio.duration > 0 && Math.abs(audio.duration - p.duration) > 0.5) { p.duration = audio.duration; emitTick(); }
  });
  audio.addEventListener('playing', () => {
    clearTimers();
    p.playing = true; p.stage = 'playing'; p.stageText = ''; p.stageDetail = ''; p.error = null; p.slow = false; p.needsTap = false; p.failStreak = 0;
    if (isFinite(audio.duration) && audio.duration > 0) p.duration = audio.duration;
    startTicker();
    if (recordedFor !== p.trackId) { recordedFor = p.trackId; store.recordPlay(p.trackId); }
    prefetchNext();
    saveProgress();
    updateMediaSession();
    emitChange();
  });
  audio.addEventListener('pause', () => {
    if (audio.ended) return;
    if (p.stage === 'playing' || p.stage === 'loading' || p.stage === 'connecting') {
      p.playing = false; p.stage = 'paused'; p.stageText = '';
      stopTicker(); saveProgress(); updateMediaSession(); emitChange();
    }
  });
  audio.addEventListener('waiting', () => {
    if (p.playing) { p.stage = 'loading'; p.stageText = '正在缓冲'; p.playing = true; emitChange(); }
  });
  audio.addEventListener('canplay', () => {
    if (p.stage === 'loading' && p.playing) { p.stage = 'playing'; p.stageText = ''; emitChange(); }
  });
  audio.addEventListener('error', () => {
    if (!audio.src) return;
    const code = audio.error ? audio.error.code : 0;
    if (code === 1) return; // aborted by us
    if (code === 2) fail('网络中断，播放已停止', '检查网络后重试', 'network');
    else if (code === 3) fail('无法解码这个音频文件', '文件可能已损坏，试试下一首', 'decode');
    else fail('当前格式无法播放', '可在设置中切换音质策略后重试', 'unsupported');
  });
  audio.addEventListener('timeupdate', () => {
    if (!p.playing) return;
    p.position = audio.currentTime || 0;
    if (Date.now() - savedAt > 10000) saveProgress();
  });
  audio.addEventListener('ended', () => { onEnd(); });

  function onEnd() {
    if (p.mode === 'repeat-one') {
      try { audio.currentTime = 0; } catch (e) { }
      safePlay(req);
      return;
    }
    const ok = goNext(true);
    if (!ok) {
      p.playing = false; stopTicker(); p.stage = 'paused'; p.position = p.duration;
      saveProgress(); emitChange();
    }
  }

  /* ---------- 进度 ---------- */
  function saveProgress() {
    if (!p.trackId) return;
    savedAt = Date.now();
    store.setProgress({ trackId: p.trackId, position: p.position || 0, queue: p.queue.slice(), index: p.index, mode: p.mode, ctxLabel: p.ctxLabel });
  }

  /* ---------- 队列与索引 ---------- */
  function buildShuffle(startIndex) {
    const n = p.queue.length;
    const rest = [];
    for (let i = 0; i < n; i++) if (i !== startIndex) rest.push(i);
    for (let i = rest.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [rest[i], rest[j]] = [rest[j], rest[i]];
    }
    p.shuffleOrder = [startIndex].concat(rest);
    p.shufflePos = 0;
  }

  function nextIndex() {
    if (!p.queue.length) return -1;
    if (p.mode === 'shuffle') {
      if (p.shufflePos + 1 < p.shuffleOrder.length) return p.shuffleOrder[p.shufflePos + 1];
      buildShuffle(p.index);
      p.shufflePos = 0;
      return p.shuffleOrder[1] != null ? p.shuffleOrder[1] : p.index;
    }
    if (p.index + 1 < p.queue.length) return p.index + 1;
    if (p.mode === 'repeat-all') return 0;
    return -1;
  }

  function goNext(auto) {
    if (p.mode === 'repeat-one' && auto) return false;
    const ni = nextIndex();
    if (ni < 0) return false;
    if (p.mode === 'shuffle' && p.shuffleOrder[p.shufflePos + 1] === ni) p.shufflePos++;
    playIndex(ni, { auto });
    return true;
  }

  function playIndex(i, opts) {
    opts = opts || {};
    if (i < 0 || i >= p.queue.length) return;
    p.index = i;
    const t = track(p.queue[i]);
    if (!t) return;
    load(t.id, 0, true);
  }

  /* ---------- 对外操作 ---------- */
  function playTrack(id, opts) {
    opts = opts || {};
    const t = track(id);
    if (!t) return;
    if (opts.queue && opts.queue.length) {
      p.queue = opts.queue.slice();
      p.index = Math.max(0, p.queue.indexOf(id));
      p.ctxLabel = opts.ctxLabel || '';
      p.mode = opts.mode || p.mode;
      if (p.mode === 'shuffle') buildShuffle(p.index);
    } else if (p.queue.indexOf(id) < 0) {
      p.queue = [id]; p.index = 0; p.ctxLabel = opts.ctxLabel || '';
    } else {
      p.index = p.queue.indexOf(id);
    }
    load(t.id, opts.position || 0, true);
  }

  function playList(ids, startIndex, ctxLabel, mode) {
    if (!ids || !ids.length) return;
    p.queue = ids.slice();
    p.index = Math.max(0, Math.min(ids.length - 1, startIndex || 0));
    p.ctxLabel = ctxLabel || '';
    if (mode) p.mode = mode;
    if (p.mode === 'shuffle') buildShuffle(p.index);
    playIndex(p.index);
  }

  function toggle() {
    if (!p.trackId) return;
    if (p.stage === 'error') { retry(); return; }
    if (p.playing) { audio.pause(); return; }
    if (p.stage === 'paused' || p.needsTap) {
      if (audio.src && audio.readyState >= 1) {
        p.needsTap = false; p.stage = 'loading'; p.stageText = '正在加载';
        safePlay(req);
      } else {
        load(p.trackId, p.position, true);
      }
    }
  }

  function pause() { if (p.playing) audio.pause(); }

  function next(auto) {
    if (!p.queue.length) return;
    if (p.mode === 'repeat-one' && !auto) {
      const ni = p.index + 1 < p.queue.length ? p.index + 1 : -1;
      if (ni >= 0) playIndex(ni, {}); else seek(0);
      return;
    }
    const ok = goNext(false);
    if (!ok) {
      p.playing = false; stopTicker(); audio.pause();
      p.stage = 'paused'; p.position = 0; saveProgress(); emitChange();
    }
  }

  function prev() {
    if (!p.queue.length) return;
    if (p.position > 3) { seek(0); return; }
    if (p.mode === 'shuffle') {
      if (p.shufflePos > 0) { p.shufflePos--; playIndex(p.shuffleOrder[p.shufflePos], {}); return; }
      seek(0); return;
    }
    const pi = p.index - 1 >= 0 ? p.index - 1 : (p.mode === 'repeat-all' ? p.queue.length - 1 : -1);
    if (pi >= 0) playIndex(pi, {}); else seek(0);
  }

  function seek(pos) {
    if (!p.trackId) return;
    const max = Math.max(0, (p.duration || 0) - 0.3);
    const target = Math.max(0, Math.min(max, pos));
    p.position = target;
    if (audio.src && audio.readyState >= 1) {
      try { audio.currentTime = target; } catch (e) { }
    }
    emitTick();
    saveProgress();
  }

  function setMode(mode) {
    p.mode = mode;
    if (mode === 'shuffle') buildShuffle(p.index);
    saveProgress();
    emitChange();
  }

  function cycleMode() {
    const order = ['order', 'repeat-all', 'repeat-one', 'shuffle'];
    setMode(order[(order.indexOf(p.mode) + 1) % order.length]);
  }

  function setVolume(v) {
    p.volume = Math.max(0, Math.min(1, v));
    p.muted = p.volume === 0;
    audio.volume = p.volume;
    audio.muted = p.muted;
    store.setPrefs({ volume: p.volume, muted: p.muted });
    emitTick();
  }
  function toggleMute() {
    p.muted = !p.muted;
    audio.muted = p.muted;
    store.setPrefs({ muted: p.muted });
    emitChange();
  }

  function addNext(id) {
    const t = track(id); if (!t) return;
    if (!p.trackId) { playTrack(id); return; }
    if (p.queue.indexOf(id) === p.index) return;
    let at = p.index + 1;
    if (p.queue.indexOf(id) >= 0) {
      const old = p.queue.indexOf(id);
      p.queue.splice(old, 1);
      if (old < at) at--;
      if (old === p.index) p.index = at - 1;
    }
    p.queue.splice(at, 0, id);
    if (p.mode === 'shuffle') buildShuffle(p.index);
    saveProgress(); emitChange();
  }

  function removeAt(idx) {
    if (idx < 0 || idx >= p.queue.length) return;
    const wasCurrent = idx === p.index;
    p.queue.splice(idx, 1);
    if (wasCurrent) {
      if (p.queue.length) { p.index = Math.min(idx, p.queue.length - 1); playIndex(p.index, {}); }
      else { stopAll(); }
      return;
    }
    if (idx < p.index) p.index--;
    if (p.mode === 'shuffle') buildShuffle(p.index);
    saveProgress(); emitChange();
  }

  function moveAt(from, to) {
    if (from === to || from < 0 || to < 0 || from >= p.queue.length || to >= p.queue.length) return;
    const curId = p.queue[p.index];
    const [m] = p.queue.splice(from, 1);
    p.queue.splice(to, 0, m);
    p.index = p.queue.indexOf(curId);
    if (p.mode === 'shuffle') buildShuffle(p.index);
    saveProgress(); emitChange();
  }

  function clearQueue() {
    if (!p.trackId) return;
    p.queue = [p.trackId]; p.index = 0;
    if (p.mode === 'shuffle') buildShuffle(0);
    saveProgress(); emitChange();
  }

  function stopAll() {
    req++; clearTimers(); stopTicker();
    audio.pause();
    try { audio.removeAttribute('src'); audio.load(); } catch (e) { }
    p.playing = false; p.stage = 'idle'; p.trackId = null; p.queue = []; p.index = -1; p.position = 0; p.duration = 0; p.error = null;
    emitChange();
  }

  function retry() {
    if (!p.trackId) return;
    const pos = p.position;
    load(p.trackId, pos, true);
  }

  function nextFromError() {
    p.failStreak = 0;
    const ok = goNext(false);
    if (!ok) { p.playing = false; p.stage = 'paused'; emitChange(); }
  }

  /* ---------- 系统媒体面板 ---------- */
  function updateMediaSession() {
    if (!('mediaSession' in navigator)) return;
    try {
      const t = p.trackId ? track(p.trackId) : null;
      if (t) {
        const al = store.album(t.albumId);
        navigator.mediaSession.metadata = new MediaMetadata({
          title: t.title, artist: t.artist, album: t.album,
          artwork: [{ src: art.cover(al || { id: t.albumId }), sizes: '512x512' }]
        });
      }
      navigator.mediaSession.playbackState = p.playing ? 'playing' : 'paused';
      const set = (k, fn) => { try { navigator.mediaSession.setActionHandler(k, fn); } catch (e) { } };
      set('play', () => toggle());
      set('pause', () => pause());
      set('previoustrack', () => prev());
      set('nexttrack', () => next());
      set('seekbackward', (d) => seek(p.position - ((d && d.seekOffset) || 10)));
      set('seekforward', (d) => seek(p.position + ((d && d.seekOffset) || 10)));
      set('seekto', (d) => { if (d && typeof d.seekTime === 'number') seek(d.seekTime); });
      if (t && isFinite(p.duration) && p.duration > 0 && navigator.mediaSession.setPositionState) {
        navigator.mediaSession.setPositionState({ duration: p.duration, playbackRate: 1, position: Math.min(p.position || 0, p.duration) });
      }
    } catch (e) { /* 部分浏览器不支持时忽略 */ }
  }

  /* ---------- 从服务器保存的状态恢复（不自动播放） ---------- */
  function syncFromStore() {
    const saved = store.state.progress;
    if (!saved || !saved.trackId || !track(saved.trackId)) return;
    req++; clearTimers(); stopTicker();
    audio.pause();
    try { audio.removeAttribute('src'); audio.load(); } catch (e) { }
    p.queue = (saved.queue && saved.queue.length ? saved.queue : [saved.trackId]).filter(id => track(id));
    p.index = Math.max(0, p.queue.indexOf(saved.trackId));
    p.trackId = saved.trackId;
    const t = track(saved.trackId);
    p.position = Math.min(saved.position || 0, Math.max(0, (t.duration || 0) - 0.5));
    p.duration = t.duration || 0;
    p.mode = saved.mode || 'order';
    p.ctxLabel = saved.ctxLabel || t.album;
    p.stage = 'paused'; p.playing = false; p.error = null; p.slow = false; p.failStreak = 0;
    if (p.mode === 'shuffle') buildShuffle(p.index);
    loadLyrics(t);
    emitChange();
  }

  function init() {
    const prefs = store.state.prefs;
    p.volume = prefs.volume != null ? prefs.volume : 0.8;
    p.muted = !!prefs.muted;
    audio.volume = p.volume; audio.muted = p.muted;
    syncFromStore();
    window.addEventListener('pagehide', saveProgress);
    window.addEventListener('beforeunload', saveProgress);
    document.addEventListener('visibilitychange', () => {
      if (document.hidden) { saveProgress(); store.flushProgressBeacon(); }
    });
  }

  const MODE_LABEL = { order: '列表顺序', 'repeat-all': '列表循环', 'repeat-one': '单曲循环', shuffle: '随机播放' };
  const MODE_ICON = { order: 'sort', 'repeat-all': 'repeat', 'repeat-one': 'repeat1', shuffle: 'shuffle' };

  return {
    state: p, onChange, onTick, init, playTrack, playList, toggle, pause, next, prev, seek, setMode, cycleMode,
    setVolume, toggleMute, addNext, removeAt, moveAt, clearQueue, stopAll, retry, nextFromError, saveProgress, syncFromStore,
    MODE_LABEL, MODE_ICON, track, audio
  };
})();
