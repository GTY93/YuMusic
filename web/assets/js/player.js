/* YuMusic 3.0 — 音频播放引擎（单 Audio 元素、快速起播、下一首轻量预加载、完整 Media Session） */
window.YM = window.YM || {};

YM.player = (function () {
  const store = YM.store;
  const D = YM.data;
  const api = YM.api;
  const art = YM.art;

  const audio = new Audio();
  audio.preload = 'auto';
  try { audio.setAttribute('playsinline', ''); audio.setAttribute('webkit-playsinline', ''); } catch (e) { }

  const p = {
    trackId: null, queue: [], index: -1, mode: 'order', ctxLabel: '',
    playing: false, position: 0, duration: 0, volume: 0.8, muted: false,
    stage: 'idle', stageText: '', stageDetail: '', error: null, slow: false,
    shuffleOrder: [], shufflePos: 0, failStreak: 0, prefetched: new Set(), needsTap: false,
    prefetch: { id: null, state: 'idle', at: 0, ms: 0 },
    lastFailure: null, metrics: null
  };

  const changeSubs = new Set(), tickSubs = new Set();
  let req = 0, timers = [], tickTimer = null, savedAt = 0, recordedFor = null;

  /* 预加载 / 计时 / 媒体面板状态 */
  let prefetchTimer = null, prefetchAbort = null;
  const prefetchDone = new Map(); // trackId -> timestamp
  let ignorePause = false;
  let loadStartedAt = 0, loadTrackId = null, loadReported = false, transcodeMode = false;
  let metaMs = 0, canplayMs = 0, bufferMs = 0, waitStartedAt = 0, wasPrefetched = false, prefetchAtLoad = 'idle';
  let lastMediaKey = '', lastPosAt = 0, mediaReady = false;
  let stallTimer = null, recoveryAttempts = 0;

  function onChange(fn) { changeSubs.add(fn); return () => changeSubs.delete(fn); }
  function onTick(fn) { tickSubs.add(fn); return () => tickSubs.delete(fn); }
  function emitChange() { changeSubs.forEach(fn => { try { fn(); } catch (e) { } }); }
  function emitTick() { tickSubs.forEach(fn => { try { fn(); } catch (e) { } }); }
  function clearTimers() { timers.forEach(clearTimeout); timers = []; clearStallTimer(); }
  function clearStallTimer() { if (stallTimer) { clearTimeout(stallTimer); stallTimer = null; } }
  function armStallTimer() {
    clearStallTimer();
    stallTimer = setTimeout(() => {
      stallTimer = null;
      if (!p.trackId || p.stage === 'error') return;
      if (p.playing && audio.readyState < 3) recoverFromStall();
    }, 15000);
  }
  function recoverFromStall() {
    if (!p.trackId || p.stage === 'error') return;
    if (typeof navigator !== 'undefined' && navigator.onLine === false) return;
    if (recoveryAttempts >= 2) {
      fail('网络连接中断，播放已停止', '恢复网络后会自动重试，也可以手动重试', 'network');
      return;
    }
    recoveryAttempts++;
    const pos = (audio && isFinite(audio.currentTime) && audio.currentTime > 0) ? audio.currentTime : (p.position || 0);
    load(p.trackId, pos, true);
  }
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
    p.lastFailure = { code: code || 'error', message, at: Date.now(), trackId: p.trackId };
    cancelPrefetch('error');
    reportPlayback(true, (code || 'error') + ': ' + message);
    updateMediaSession(true);
    emitChange();
  }

  /* ---------- 轻量预加载：服务端预暖下一首连接并缓存开头少量数据 ---------- */
  function prefetchAllowed() {
    if (!store.state.prefs.prefetch) return false;
    if (D.settings && D.settings.prefetchEnabled === false) return false;
    const c = navigator.connection || navigator.mozConnection || navigator.webkitConnection;
    if (c && (c.saveData || /(^|-)2g$/.test(String(c.effectiveType || '')))) return false;
    return true;
  }

  function prefetchFresh(id) {
    const at = prefetchDone.get(id);
    if (!at) return false;
    if (Date.now() - at > 180000) { prefetchDone.delete(id); return false; }
    return true;
  }

  function cancelPrefetch(reason) {
    if (prefetchTimer) { clearTimeout(prefetchTimer); prefetchTimer = null; }
    if (prefetchAbort) { try { prefetchAbort.abort(); } catch (e) { } prefetchAbort = null; }
    if (p.prefetch && p.prefetch.state === 'loading') {
      p.prefetch = { id: null, state: reason || 'cancelled', at: Date.now(), ms: 0 };
    }
  }

  /* 纯函数：预测下一首索引，不修改随机播放顺序 */
  function peekNextIndex() {
    if (!p.queue.length) return -1;
    if (p.mode === 'repeat-one') return -1;
    if (p.mode === 'shuffle') {
      if (p.shuffleOrder.length > 1 && p.shufflePos + 1 < p.shuffleOrder.length) return p.shuffleOrder[p.shufflePos + 1];
      if (p.queue.length > 1) {
        let pick = Math.floor(Math.random() * p.queue.length);
        if (pick === p.index) pick = (pick + 1) % p.queue.length;
        return pick;
      }
      return -1;
    }
    if (p.index + 1 < p.queue.length) return p.index + 1;
    if (p.mode === 'repeat-all' && p.queue.length) return 0;
    return -1;
  }

  function maybePrefetch() {
    prefetchTimer = null;
    if (!p.playing || !p.trackId || p.stage !== 'playing') return;
    if (!prefetchAllowed()) {
      p.prefetch = { id: null, state: 'off', at: Date.now(), ms: 0 };
      emitTick();
      return;
    }
    if (audio.readyState < 3) return; // 当前歌曲还没缓冲好，先不抢带宽
    const ni = peekNextIndex();
    if (ni < 0 || ni === p.index) return;
    const id = p.queue[ni];
    if (!id || id === p.trackId) return;
    const t = track(id);
    if (!t || !t.available) return;
    if (prefetchFresh(id)) {
      if (!p.prefetch || p.prefetch.id !== id || p.prefetch.state !== 'ready') {
        p.prefetch = { id, state: 'ready', at: Date.now(), ms: 0 };
        emitTick();
      }
      return;
    }
    if (needsTranscode(t) && !t.cached) {
      p.prefetch = { id, state: 'skipped', at: Date.now(), ms: 0 };
      emitTick();
      return;
    }
    cancelPrefetch('cancelled');
    const ctrl = typeof AbortController !== 'undefined' ? new AbortController() : null;
    prefetchAbort = ctrl;
    p.prefetch = { id, state: 'loading', at: Date.now(), ms: 0 };
    const started = (window.performance && performance.now) ? performance.now() : Date.now();
    const url = '/api/tracks/' + encodeURIComponent(id) + '/prewarm?quality=' + encodeURIComponent(store.state.prefs.quality || 'auto');
    fetch(url, {
      credentials: 'same-origin',
      headers: { 'X-YM-Device': YM.device ? YM.device.id : '' },
      signal: ctrl ? ctrl.signal : undefined
    })
      .then(r => r.ok ? r.json() : Promise.reject(new Error('HTTP ' + r.status)))
      .then(res => {
        if (prefetchAbort !== ctrl) return;
        prefetchAbort = null;
        const ms = Math.round(((window.performance && performance.now) ? performance.now() : Date.now()) - started);
        if (res && res.skipped) {
          p.prefetch = { id, state: 'skipped', at: Date.now(), ms, bytes: 0 };
          emitTick();
          return;
        }
        prefetchDone.set(id, Date.now());
        p.prefetch = { id, state: 'ready', at: Date.now(), ms, bytes: res ? res.bytes : 0, totalMs: res ? res.totalMs : ms, server: true };
        emitTick();
      })
      .catch(() => {
        if (prefetchAbort !== ctrl) return;
        prefetchAbort = null;
        const ms = Math.round(((window.performance && performance.now) ? performance.now() : Date.now()) - started);
        p.prefetch = { id, state: 'error', at: Date.now(), ms };
      });
  }

  function schedulePrefetch() {
    if (prefetchTimer) clearTimeout(prefetchTimer);
    prefetchTimer = setTimeout(maybePrefetch, 600);
  }

  function startTicker() {
    if (tickTimer) return;
    tickTimer = setInterval(() => {
      if (!p.playing) return;
      p.position = audio.currentTime || 0;
      if (isFinite(audio.duration) && audio.duration > 0) p.duration = audio.duration;
      emitTick();
      updateMediaSession(false);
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
          p.needsTap = true; p.playing = false; p.stage = 'paused'; p.stageText = ''; ignorePause = false;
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

  /* 上报一次切歌耗时（成功或失败），用于后台播放诊断 */
  function reportPlayback(failed, failure) {
    if (loadReported || !p.trackId) return;
    loadReported = true;
    const t = track(p.trackId);
    if (!t) return;
    const now = (window.performance && performance.now) ? performance.now() : Date.now();
    const payload = {
      trackId: String(p.trackId),
      title: t.title || '',
      source: t.source || 'local',
      ext: t.ext || '',
      quality: store.state.prefs.quality || 'auto',
      transcode: !!transcodeMode,
      prefetched: !!wasPrefetched,
      prefetchState: prefetchAtLoad || 'idle',
      clickToPlayMs: Math.max(0, Math.round(now - loadStartedAt)),
      metadataMs: Math.round(metaMs),
      canplayMs: Math.round(canplayMs),
      bufferMs: Math.round(bufferMs),
      failed: !!failed,
      failure: failure || '',
      device: YM.device ? YM.device.kind : ''
    };
    try {
      fetch('/api/playback/report', {
        method: 'POST', credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', 'X-YM-CSRF': '1', 'X-YM-Device': YM.device ? YM.device.id : '' },
        body: JSON.stringify(payload), keepalive: true
      }).catch(() => { });
    } catch (e) { }
  }

  /* 加载并播放某首曲目。在用户手势内同步设置 src 并调用 play()，避免 iOS 丢失手势授权。 */
  function load(trackId, startAt, autoplay) {
    const t = track(trackId);
    if (!t) return;
    const my = ++req;
    clearTimers(); stopTicker();
    cancelPrefetch('cancelled');
    prefetchAtLoad = p.prefetch ? p.prefetch.state : 'idle';
    wasPrefetched = prefetchFresh(trackId);
    p.error = null; p.slow = false; p.needsTap = false; p.stageDetail = '';
    if (p.trackId !== trackId) recoveryAttempts = 0;
    p.trackId = trackId;
    p.position = Math.max(0, startAt || 0);
    p.duration = t.duration || 0;
    p.playing = false;
    recordedFor = null;

    loadStartedAt = (window.performance && performance.now) ? performance.now() : Date.now();
    loadTrackId = trackId; loadReported = false;
    metaMs = 0; canplayMs = 0; bufferMs = 0; waitStartedAt = 0;
    transcodeMode = needsTranscode(t);
    p.metrics = { startedAt: Date.now(), transcode: transcodeMode, prefetched: wasPrefetched };

    const transcode = transcodeMode;
    if (transcode) {
      p.stage = 'transcode'; p.stageText = '正在准备兼容版本'; p.stageDetail = t.cached ? '使用已缓存的兼容版本' : '首次播放需要转换，完成后会缓存';
    } else {
      p.stage = t.source === 'webdav' ? 'connecting' : 'loading';
      p.stageText = t.source === 'webdav' ? (wasPrefetched ? '正在加载' : '正在连接曲库') : '正在加载';
    }

    // 立即切换音频源，不等待封面/歌词/接口请求。直接替换 src 即可中止上一首，
    // 避免先清空 src 再 load 触发多余的 error 事件。
    ignorePause = true;
    try { audio.pause(); } catch (e) { }
    if (p.position > 0.5) {
      const onMeta = () => {
        try { audio.currentTime = p.position; } catch (e) { }
        audio.removeEventListener('loadedmetadata', onMeta);
      };
      audio.addEventListener('loadedmetadata', onMeta);
    }
    audio.src = transcode
      ? '/api/tracks/' + encodeURIComponent(trackId) + '/transcode'
      : '/api/tracks/' + encodeURIComponent(trackId) + '/stream';
    try { audio.load(); } catch (e) { }

    updateMediaSession(true);
    emitChange();
    scheduleSlowTimers(my, t);
    if (autoplay) safePlay(my);

    // 转码路径同时拉取播放计划，仅用于尽早展示“未开启转码/曲目不可用”等明确错误
    if (transcode) {
      api.get('/api/tracks/' + encodeURIComponent(trackId) + '/audio?quality=' + encodeURIComponent(store.state.prefs.quality || 'auto'))
        .then(res => {
          if (my !== req) return;
          if (res && res.available === false) { fail('曲目暂时不可用', '文件可能已被移动或曲源离线，可重新扫描曲源', 'unavailable'); }
        })
        .catch(err => {
          if (my !== req) return;
          const hint = err.code === 'transcode_disabled' ? '该曲源未开启转码，可在设置中切换音质策略或联系管理员' : '请检查曲源连接后重试';
          fail(err.message || '无法准备音频', hint, err.code || 'load_failed');
        });
    }
    // 歌词在音频请求发出后异步加载，不阻塞起播
    loadLyrics(t);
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
    if (loadTrackId === p.trackId && !metaMs) {
      metaMs = ((window.performance && performance.now) ? performance.now() : Date.now()) - loadStartedAt;
    }
    if (isFinite(audio.duration) && audio.duration > 0) { p.duration = audio.duration; emitTick(); updateMediaSession(true); }
  });
  audio.addEventListener('durationchange', () => {
    if (isFinite(audio.duration) && audio.duration > 0 && Math.abs(audio.duration - p.duration) > 0.5) {
      p.duration = audio.duration; emitTick(); updateMediaSession(true);
    }
  });
  audio.addEventListener('playing', () => {
    clearTimers();
    ignorePause = false;
    if (waitStartedAt) { bufferMs += ((window.performance && performance.now) ? performance.now() : Date.now()) - waitStartedAt; waitStartedAt = 0; }
    const wasPlaying = p.playing;
    p.playing = true; p.stage = 'playing'; p.stageText = ''; p.stageDetail = ''; p.error = null; p.slow = false; p.needsTap = false; p.failStreak = 0;
    recoveryAttempts = 0; clearStallTimer();
    if (isFinite(audio.duration) && audio.duration > 0) p.duration = audio.duration;
    startTicker();
    if (recordedFor !== p.trackId) { recordedFor = p.trackId; store.recordPlay(p.trackId); }
    if (!loadReported) reportPlayback(false, '');
    schedulePrefetch();
    if (!wasPlaying) saveProgress();
    updateMediaSession(true);
    emitChange();
  });
  audio.addEventListener('pause', () => {
    if (ignorePause) return;
    if (audio.ended) return;
    if (p.stage === 'playing' || p.stage === 'loading' || p.stage === 'connecting' || p.stage === 'transcode') {
      p.playing = false; p.stage = 'paused'; p.stageText = '';
      clearStallTimer(); recoveryAttempts = 0;
      cancelPrefetch('paused');
      stopTicker(); saveProgress(); updateMediaSession(true); emitChange();
    }
  });
  audio.addEventListener('waiting', () => {
    if (p.playing) {
      if (!waitStartedAt) waitStartedAt = (window.performance && performance.now) ? performance.now() : Date.now();
      p.stage = 'loading'; p.stageText = '正在缓冲'; armStallTimer(); emitChange();
    }
  });
  audio.addEventListener('stalled', () => {
    if (p.playing) { p.stage = 'loading'; p.stageText = '正在缓冲'; armStallTimer(); emitChange(); }
  });
  audio.addEventListener('progress', () => {
    if (p.playing && audio.readyState >= 3) { clearStallTimer(); if (p.stage === 'loading') { p.stage = 'playing'; p.stageText = ''; emitChange(); } }
  });
  audio.addEventListener('canplay', () => {
    if (loadTrackId === p.trackId && !canplayMs) {
      canplayMs = ((window.performance && performance.now) ? performance.now() : Date.now()) - loadStartedAt;
    }
    clearStallTimer();
    if (p.stage === 'loading' && p.playing) { p.stage = 'playing'; p.stageText = ''; emitChange(); }
  });
  audio.addEventListener('error', () => {
    if (!audio.src) return;
    if (ignorePause) return;
    if (p.stage === 'error' || p.stage === 'idle') return;
    if (loadTrackId !== p.trackId) return;
    if (typeof navigator !== 'undefined' && navigator.onLine === false) {
      fail('网络已断开，播放已停止', '恢复网络后会自动重试，也可以手动重试', 'network');
      return;
    }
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
  audio.addEventListener('ended', () => { clearStallTimer(); onEnd(); });

  function onEnd() {
    if (p.mode === 'repeat-one') {
      try { audio.currentTime = 0; } catch (e) { }
      safePlay(req);
      return;
    }
    const ok = goNext(true);
    if (!ok) {
      p.playing = false; stopTicker(); p.stage = 'paused'; p.position = p.duration;
      saveProgress(); updateMediaSession(true); emitChange();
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
    if (!t) {
      // 曲目被删除时跳过，避免队列整体失效
      if (p.queue.length > 1) {
        const q = p.queue.slice();
        q.splice(i, 1);
        p.queue = q;
        if (p.index >= q.length) p.index = 0;
        playIndex(Math.min(p.index, q.length - 1), opts);
      }
      return;
    }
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
    if (!p.queue.length) {
      if (p.trackId) { p.queue = [p.trackId]; p.index = 0; } else return;
    }
    if (p.mode === 'repeat-one' && !auto) {
      const ni = p.index + 1 < p.queue.length ? p.index + 1 : -1;
      if (ni >= 0) playIndex(ni, {}); else seek(0);
      return;
    }
    const ok = goNext(false);
    if (!ok) {
      p.playing = false; stopTicker(); audio.pause();
      p.stage = 'paused'; p.position = 0; saveProgress(); updateMediaSession(true); emitChange();
    }
  }

  function prev() {
    if (!p.queue.length) {
      if (p.trackId) { p.queue = [p.trackId]; p.index = 0; } else return;
    }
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
      try {
        if (typeof audio.fastSeek === 'function' && Math.abs((audio.currentTime || 0) - target) > 10) audio.fastSeek(target);
        else audio.currentTime = target;
      } catch (e) { }
    }
    emitTick();
    updateMediaSession(true);
    saveProgress();
  }

  function setMode(mode) {
    p.mode = mode;
    if (mode === 'shuffle') buildShuffle(p.index);
    cancelPrefetch('mode');
    saveProgress();
    emitChange();
    if (p.playing) schedulePrefetch();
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
    cancelPrefetch('queue');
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
    cancelPrefetch('queue');
    saveProgress(); emitChange();
  }

  function moveAt(from, to) {
    if (from === to || from < 0 || to < 0 || from >= p.queue.length || to >= p.queue.length) return;
    const curId = p.queue[p.index];
    const [m] = p.queue.splice(from, 1);
    p.queue.splice(to, 0, m);
    p.index = p.queue.indexOf(curId);
    if (p.mode === 'shuffle') buildShuffle(p.index);
    cancelPrefetch('queue');
    saveProgress(); emitChange();
  }

  function clearQueue() {
    if (!p.trackId) return;
    p.queue = [p.trackId]; p.index = 0;
    if (p.mode === 'shuffle') buildShuffle(0);
    cancelPrefetch('queue');
    saveProgress(); emitChange();
  }

  function stopAll() {
    req++; clearTimers(); stopTicker(); cancelPrefetch('stopped');
    audio.pause();
    try { audio.removeAttribute('src'); audio.load(); } catch (e) { }
    p.playing = false; p.stage = 'idle'; p.trackId = null; p.queue = []; p.index = -1; p.position = 0; p.duration = 0; p.error = null;
    lastMediaKey = '';
    updateMediaSession(true);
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

  /* ---------- 系统媒体面板（锁屏 / 控制中心 / 蓝牙 / 车载） ---------- */
  function setupMediaSession() {
    if (!('mediaSession' in navigator) || mediaReady) return;
    const ms = navigator.mediaSession;
    const set = (k, fn) => { try { ms.setActionHandler(k, fn); } catch (e) { } };
    set('play', () => {
      if (p.stage === 'error') { retry(); return; }
      if (!p.playing) toggle();
    });
    set('pause', () => pause());
    set('previoustrack', () => prev());
    set('nexttrack', () => next());
    set('seekto', (d) => { if (d && typeof d.seekTime === 'number') seek(d.seekTime); });
    // 清除 ±10 秒按钮，让 iOS 锁屏/控制中心显示上一首、下一首
    set('seekbackward', null);
    set('seekforward', null);
    set('stop', () => { pause(); });
    mediaReady = true;
  }

  function updateMediaSession(force) {
    if (!('mediaSession' in navigator)) return;
    try {
      setupMediaSession();
      const ms = navigator.mediaSession;
      const t = p.trackId ? track(p.trackId) : null;
      if (t) {
        const key = [p.trackId, t.title, t.artist, t.album, t.albumId].join('|');
        if (force || key !== lastMediaKey) {
          lastMediaKey = key;
          const al = store.album(t.albumId);
          const src = new URL(art.cover(al || { id: t.albumId }), location.href).href;
          const type = /\.svg(\?|$)/i.test(src) ? 'image/svg+xml' : 'image/jpeg';
          try {
            ms.metadata = new MediaMetadata({
              title: t.title || '未知歌曲',
              artist: t.artist || '未知歌手',
              album: t.album || '',
              artwork: [
                { src, sizes: '512x512', type },
                { src, sizes: '256x256', type }
              ]
            });
          } catch (e) { }
        }
        ms.playbackState = p.playing ? 'playing' : (p.stage === 'error' ? 'none' : 'paused');
        if (isFinite(p.duration) && p.duration > 0 && typeof ms.setPositionState === 'function') {
          const now = Date.now();
          if (force || now - lastPosAt > 900) {
            lastPosAt = now;
            const pos = Math.max(0, Math.min(p.position || 0, p.duration));
            try { ms.setPositionState({ duration: p.duration, playbackRate: 1, position: pos }); } catch (e) { }
          }
        }
      } else {
        ms.metadata = null;
        ms.playbackState = 'none';
      }
    } catch (e) { /* 部分浏览器不支持时忽略 */ }
  }

  /* ---------- 从服务器保存的状态恢复（不自动播放） ---------- */
  function syncFromStore() {
    const saved = store.state.progress;
    if (!saved || !saved.trackId || !track(saved.trackId)) return;
    req++; clearTimers(); stopTicker(); cancelPrefetch('restore');
    audio.pause();
    try { audio.removeAttribute('src'); audio.load(); } catch (e) { }
    p.queue = (saved.queue && saved.queue.length ? saved.queue : [saved.trackId]).filter(id => track(id));
    if (!p.queue.length) p.queue = [saved.trackId];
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
    updateMediaSession(true);
    emitChange();
  }

  function init() {
    const prefs = store.state.prefs;
    p.volume = prefs.volume != null ? prefs.volume : 0.8;
    p.muted = !!prefs.muted;
    audio.volume = p.volume; audio.muted = p.muted;
    setupMediaSession();
    syncFromStore();
    window.addEventListener('pagehide', saveProgress);
    window.addEventListener('beforeunload', saveProgress);
    document.addEventListener('visibilitychange', () => {
      if (document.hidden) { saveProgress(); store.flushProgressBeacon(); }
    });
    // 页面重新可见时同步一次系统媒体面板（iOS 从后台返回）
    document.addEventListener('visibilitychange', () => {
      if (!document.hidden) { updateMediaSession(true); }
    });
    window.addEventListener('offline', () => {
      if (p.trackId) saveProgress();
    });
    window.addEventListener('online', () => {
      if (!p.trackId) return;
      if (p.stage === 'error' && p.error && p.error.code === 'network') { recoveryAttempts = 0; retry(); return; }
      // 网络恢复时若仍在等待缓冲，从当前进度重新建立连接
      if (p.playing && (audio.readyState < 3 || p.stage === 'loading')) {
        recoveryAttempts = 0;
        load(p.trackId, (audio && isFinite(audio.currentTime) && audio.currentTime > 0) ? audio.currentTime : (p.position || 0), true);
      }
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
