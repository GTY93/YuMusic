/* YuMusic 3.0 — 应用外壳：登录、路由、播放条、队列、播放页、歌词、快捷键 */
window.YM = window.YM || {};

YM.app = (function () {
  const { esc, icon, fmtTime, fmtRel } = YM.ui;
  const store = YM.store, player = YM.player, D = YM.data, V = YM.views, art = YM.art, ui = YM.ui, api = YM.api;

  let route = { name: 'home', params: {}, segs: [] };
  let npOpen = false, npLyrics = false, queueOpen = false;
  let lyrFollow = true, lyrAutoAt = 0, activeLyric = -1;
  let npSig = '';
  let rafPending = false, pendingKeep = true;
  let recentSearches = [];
  let searchTimer = null;
  let drag = null;
  let lastFocus = null;
  let songsLimit = 80;
  let lastRouteSig = '';
  let started = false;
  const reduced = matchMedia('(prefers-reduced-motion: reduce)');

  /* ---------- 小工具 ---------- */
  function readJSON(key, fallback) { try { return JSON.parse(localStorage.getItem(key)) || fallback; } catch (e) { return fallback; } }
  function writeJSON(key, val) { try { localStorage.setItem(key, JSON.stringify(val)); } catch (e) { } }

  function parseHash() {
    const raw = (location.hash || '#/home').replace(/^#\/?/, '');
    const [pathPart, queryPart] = raw.split('?');
    const params = {};
    new URLSearchParams(queryPart || '').forEach((v, k) => { params[k] = v; });
    const segs = pathPart.split('/').filter(Boolean).map(s => { try { return decodeURIComponent(s); } catch (e) { return s; } });
    return { name: segs[0] || 'home', params, segs, id: segs[1] || '' };
  }

  function go(hash) { if (location.hash === hash) { renderRoute(false); } else location.hash = hash; }

  /* 页面滚动位置记忆：返回上一页时恢复 */
  const scrollMem = {};
  function routeKey(r) { return [r.name, r.id, new URLSearchParams(r.params).toString()].join('|'); }

  /* ---------- 登录 ---------- */
  function showLogin() {
    if (document.getElementById('login-screen')) return;
    const app = document.getElementById('app');
    if (app) app.style.display = 'none';
    document.body.classList.add('is-login');
    const site = { name: '宇见 · 音乐', desc: '私人音乐库：整理、播放和记录', guestAccess: false };
    api.get('/api/public/site').then(res => {
      if (res && res.settings) {
        site.name = res.settings.siteName || site.name;
        site.desc = res.settings.siteDescription || site.desc;
        site.guestAccess = !!res.settings.guestAccess;
      }
    }).catch(() => { }).finally(() => {
      const el = document.createElement('div');
      el.id = 'login-screen';
      el.className = 'login-wrap';
      el.innerHTML = `<form class="login-card" id="login-form" novalidate>
          <img class="login-mark" src="assets/icons/yumusic-mark.svg" alt="">
          <h1 class="login-title">${esc(site.name)}</h1>
          <p class="login-sub">${esc(site.desc)}</p>
          <label class="field"><span class="field-label">用户名</span><input id="login-user" type="text" autocomplete="username" autocapitalize="off" spellcheck="false" placeholder="管理员或成员账号" autofocus></label>
          <label class="field"><span class="field-label">密码</span><input id="login-pass" type="password" autocomplete="current-password" placeholder="登录密码"></label>
          <div class="login-err" id="login-err" hidden></div>
          <button class="btn btn-primary btn-lg login-btn" type="submit" id="login-submit">登录</button>
          ${site.guestAccess ? `<button class="btn btn-ghost btn-lg login-btn" type="button" data-act="login-guest">以访客身份浏览</button>` : ''}
          <p class="login-note">${site.guestAccess ? '访客可浏览与播放，不能修改歌单和收藏。' : '本站不开放注册，账号由管理员在后台创建。'}</p>
        </form>`;
      document.body.appendChild(el);
      const form = el.querySelector('#login-form');
      const errEl = el.querySelector('#login-err');
      const btn = el.querySelector('#login-submit');
      const showErr = (msg) => { errEl.textContent = msg; errEl.hidden = !msg; };
      form.addEventListener('submit', (e) => {
        e.preventDefault();
        const username = el.querySelector('#login-user').value.trim();
        const password = el.querySelector('#login-pass').value;
        if (!username || !password) { showErr('请输入用户名和密码'); return; }
        btn.disabled = true; btn.textContent = '正在登录…'; showErr('');
        api.post('/api/auth/login', { username, password })
          .then(() => location.reload())
          .catch(err => { btn.disabled = false; btn.textContent = '登录'; showErr(err.message || '登录失败'); });
      });
      const guestBtn = el.querySelector('[data-act="login-guest"]');
      if (guestBtn) guestBtn.addEventListener('click', () => {
        guestBtn.disabled = true;
        api.post('/api/auth/guest').then(() => location.reload()).catch(err => { guestBtn.disabled = false; showErr(err.message || '访客访问未开启'); });
      });
    });
  }

  function hideLogin() {
    const el = document.getElementById('login-screen');
    if (el) el.remove();
    document.body.classList.remove('is-login');
    const app = document.getElementById('app');
    if (app) app.style.display = '';
  }

  /* ---------- 主题 ---------- */
  const mq = matchMedia('(prefers-color-scheme: dark)');
  function resolvedTheme() { const t = store.state.prefs.theme; return t === 'system' ? (mq.matches ? 'dark' : 'light') : t; }
  function applyTheme() {
    const th = resolvedTheme();
    document.documentElement.dataset.theme = th;
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute('content', th === 'dark' ? '#101214' : '#FBFBFC');
    const btn = document.querySelector('[data-theme-btn]');
    if (btn) { btn.innerHTML = icon(th === 'dark' ? 'moon' : 'sun'); btn.setAttribute('aria-label', '切换主题（当前' + (th === 'dark' ? '深色' : '浅色') + '）'); }
  }

  /* ---------- 侧栏 ---------- */
  const NAV = [['#/home', 'home', '现在听', 'home'], ['#/library', 'library', '音乐库', 'library'], ['#/likes', 'heart', '我喜欢', 'likes'], ['#/recent', 'clock', '最近播放', 'recent']];

  function sidebarHTML() {
    const guest = store.state.user.role === 'guest';
    return `<a class="side-brand" href="#/home" aria-label="宇见音乐 首页"><img class="brand-mark" src="assets/icons/yumusic-mark.svg" alt=""><span class="brand-name">宇见音乐</span></a>
      <nav class="side-nav" aria-label="主导航">${NAV.map(n => `<a class="side-link" href="${n[0]}" data-nav="${n[3]}">${icon(n[1])}<span>${n[2]}</span></a>`).join('')}</nav>
      <div class="side-head"><span>歌单</span>${guest ? '' : `<button class="side-add" type="button" data-act="new-playlist" aria-label="新建歌单" title="新建歌单">${icon('plus')}</button>`}</div>
      <div class="side-pl-list" id="side-pl-list"></div>
      <div class="side-foot"><a class="side-link" href="#/settings" data-nav="settings">${icon('settings')}<span>设置</span></a></div>`;
  }

  function renderSidePlaylists() {
    const el = document.getElementById('side-pl-list');
    if (!el) return;
    el.innerHTML = store.state.playlists.map(p => `<a class="side-pl" href="#/playlist/${p.id}" data-pl="${p.id}"><span>${esc(p.name)}</span></a>`).join('');
  }

  function mobilenavHTML() {
    const items = [['#/home', 'home', '现在听', 'home'], ['#/library', 'library', '音乐库', 'library'], ['#/search', 'search', '搜索', 'search'], ['#/me', 'user', '我的', 'me']];
    return items.map(i => `<a class="mnav-item" href="${i[0]}" data-mnav="${i[3]}">${icon(i[1])}<span>${i[2]}</span></a>`).join('');
  }

  function topbarHTML() {
    return `<a class="top-brand" href="#/home" aria-label="宇见音乐 首页"><img src="assets/icons/yumusic-mark.svg" alt=""><span>宇见音乐</span></a>
      <button class="icon-btn top-back" type="button" data-act="back" aria-label="返回">${icon('arrowLeft')}</button>
      <form class="search-box top-search" role="search" data-search-form>
        <span class="search-ico">${icon('search')}</span>
        <input id="global-search" type="search" placeholder="搜索歌曲、歌手、专辑或歌单" autocomplete="off" enterkeyhint="search" aria-label="搜索">
        <button class="search-clear" type="button" data-act="search-clear" aria-label="清除搜索" hidden>${icon('x')}</button>
        <kbd class="search-kbd">Ctrl K</kbd>
      </form>
      <div class="top-right">
        <button class="icon-btn" type="button" data-act="theme-cycle" data-theme-btn aria-label="切换主题">${icon('moon')}</button>
        <button class="avatar-btn" type="button" data-act="user-menu" aria-label="账号菜单"><img src="assets/icons/yumusic-mark.svg" alt=""></button>
      </div>`;
  }

  function syncNav() {
    const n = route.name;
    const map = { home: 'home', library: 'library', playlist: 'library', album: 'library', artist: 'library', folders: 'library', likes: 'likes', recent: 'recent', search: 'search', me: 'me', settings: 'me' };
    const active = map[n] || '';
    document.querySelectorAll('[data-nav]').forEach(el => el.classList.toggle('is-on', el.dataset.nav === active || (el.dataset.nav === 'settings' && n === 'settings')));
    document.querySelectorAll('[data-mnav]').forEach(el => el.classList.toggle('is-on', el.dataset.mnav === active));
    document.querySelectorAll('.side-pl').forEach(el => el.classList.toggle('is-on', n === 'playlist' && el.dataset.pl === route.id));
    document.body.dataset.route = n;
  }

  /* ---------- 播放条 ---------- */
  function playerBarHTML() {
    const p = player.state;
    const t = p.trackId ? store.track(p.trackId) : null;
    if (!t) {
      return `<div class="player-left"><div class="player-empty"><img src="assets/icons/yumusic-mark.svg" alt=""><span>还没有播放的歌曲</span></div></div><div class="player-center"></div><div class="player-right"></div>`;
    }
    const al = store.album(t.albumId);
    const busy = ['loading', 'connecting', 'reading', 'transcode'].indexOf(p.stage) >= 0;
    const err = p.stage === 'error';
    return `<div class="player-left">
        <img class="player-cover" src="${art.cover(al)}" alt="">
        <div class="player-meta">
          <div class="player-title">${esc(t.title)}</div>
          <div class="player-artist">${err ? '<span class="err">播放失败 · ' + esc(t.artist) + '</span>' : esc(t.artist)}</div>
        </div>
        ${V.likeBtn(t.id)}
      </div>
      <div class="player-center">
        <div class="player-btns">
          <button class="icon-btn mode-btn" type="button" data-act="mode" aria-label="播放模式：${player.MODE_LABEL[p.mode]}" title="${player.MODE_LABEL[p.mode]}">${icon(player.MODE_ICON[p.mode])}</button>
          <button class="icon-btn" type="button" data-act="prev" aria-label="上一首">${icon('prev')}</button>
          <button class="play-btn" type="button" data-act="toggle" aria-label="${p.playing ? '暂停' : '播放'}">${icon(p.playing ? 'pause' : err ? 'refresh' : 'play')}</button>
          <button class="icon-btn" type="button" data-act="next" aria-label="下一首">${icon('next')}</button>
          <span class="player-mode-label">${player.MODE_LABEL[p.mode]}</span>
        </div>
        ${err ? `<div class="player-err"><span>${esc(p.error.message)}</span><button class="link link-btn" type="button" data-act="np-retry">重试</button></div>` : V.progress(p.duration, p.position, 'bar')}
        ${busy ? `<div class="player-stage"><span class="spin"></span>${esc(p.stageText)}${p.stageDetail ? ' · ' + esc(p.stageDetail) : ''}</div>` : ''}
      </div>
      <div class="player-right">
        <button class="icon-btn" type="button" data-act="np-open" data-lyrics="1" aria-label="歌词">${icon('lyrics')}</button>
        <button class="icon-btn" type="button" data-act="np-queue" aria-label="播放队列">${icon('queue')}</button>
        <div class="volume">
          <button class="icon-btn" type="button" data-act="mute" aria-label="${p.muted || p.volume === 0 ? '取消静音' : '静音'}">${icon(p.muted || p.volume === 0 ? 'volumeX' : 'volume')}</button>
          <div class="volume-bar" data-act="volume" data-vol role="slider" tabindex="0" aria-label="音量" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${Math.round((p.muted ? 0 : p.volume) * 100)}"><div class="volume-fill" data-vol-fill style="width:${(p.muted ? 0 : p.volume) * 100}%"></div></div>
        </div>
        <button class="icon-btn" type="button" data-act="np-open" aria-label="展开播放页">${icon('expand')}</button>
      </div>`;
  }

  function miniBarHTML() {
    const p = player.state;
    const t = p.trackId ? store.track(p.trackId) : null;
    if (!t) return '';
    const al = store.album(t.albumId);
    const pct = p.duration ? Math.min(100, (p.position / p.duration) * 100) : 0;
    return `<div class="mini-bar" data-act="np-open" role="button" tabindex="0" aria-label="展开播放页：${esc(t.title)}">
      <div class="mini-line"><span data-mini-fill style="width:${pct}%"></span></div>
      <img class="mini-art" src="${art.cover(al)}" alt="">
      <div class="mini-text"><div class="mini-t">${esc(t.title)}</div><div class="mini-s">${p.stage === 'error' ? '播放失败' : esc(t.artist)}</div></div>
      <button class="icon-btn mini-btn" type="button" data-act="toggle" aria-label="${p.playing ? '暂停' : '播放'}">${icon(p.playing ? 'pause' : 'play')}</button>
      <button class="icon-btn mini-btn" type="button" data-act="next" aria-label="下一首">${icon('next')}</button>
      <button class="icon-btn mini-btn" type="button" data-act="np-queue" aria-label="队列">${icon('queue')}</button>
    </div>`;
  }

  /* ---------- 视图 ---------- */
  function viewHTML() {
    const n = route.name, p = route.params;
    if (n === 'home') return V.home();
    if (n === 'library') return V.library(p);
    if (n === 'search') return V.search(p);
    if (n === 'likes') return V.likes();
    if (n === 'recent') return V.recent();
    if (n === 'folders') return V.folders(p);
    if (n === 'playlist') return V.playlist({ id: route.id });
    if (n === 'album') return V.album({ id: route.id });
    if (n === 'artist') return V.artist({ id: route.id });
    if (n === 'settings') return V.settings();
    if (n === 'me') return V.me();
    return V.notFound();
  }

  function renderRoute(keepScroll) {
    const view = document.getElementById('view');
    const sig = routeKey(route);
    if (sig !== lastRouteSig) { lastRouteSig = sig; songsLimit = 80; }
    const y = keepScroll ? window.scrollY : 0;
    view.innerHTML = viewHTML();
    if (keepScroll) window.scrollTo(0, y); else window.scrollTo(0, 0);
    syncNav();
    const input = document.getElementById('global-search');
    if (input && document.activeElement !== input) {
      const q = route.name === 'search' ? (route.params.q || '') : '';
      if (input.value !== q) input.value = q;
      input.parentElement.classList.toggle('has-value', !!input.value);
      const clr = input.parentElement.querySelector('.search-clear');
      if (clr) clr.hidden = !input.value;
    }
    document.title = titleFor();
  }

  function refresh() {
    renderSidePlaylists();
    document.getElementById('player').innerHTML = playerBarHTML();
    const mini = document.getElementById('mini');
    mini.innerHTML = miniBarHTML();
    mini.hidden = !player.state.trackId;
    renderRoute(pendingKeep);
    if (queueOpen) renderQueue();
    if (npOpen) syncNowPlaying();
    applyTheme();
  }

  function scheduleRefresh(keep) {
    pendingKeep = pendingKeep && keep;
    if (rafPending) return;
    rafPending = true;
    requestAnimationFrame(() => { rafPending = false; const k = pendingKeep; pendingKeep = true; refresh(); });
  }

  /* ---------- 队列 ---------- */
  function renderQueue() {
    const el = document.getElementById('queue');
    el.hidden = !queueOpen;
    document.body.classList.toggle('queue-open', queueOpen);
    if (!queueOpen) { el.innerHTML = ''; return; }
    const p = player.state;
    const cur = p.trackId ? store.track(p.trackId) : null;
    const upcoming = p.queue.map((id, i) => ({ id, i })).filter(x => x.i > p.index);
    const rowHTML = (id, i, isCur) => {
      const t = store.track(id);
      if (!t) return '';
      return `<div class="qrow${isCur ? ' is-current' : ''}" data-qindex="${i}"${isCur ? '' : ' data-act="queue-play" draggable="true"'}>
        <span class="qgrip" aria-hidden="true">${icon('grip')}</span>
        <img class="qcover" src="${art.cover(store.album(t.albumId))}" alt="">
        <div class="qmain"><div class="qtitle">${esc(t.title)}</div><div class="qsub">${esc(t.artist)}${isCur ? ' · 正在播放' : ''}</div></div>
        <button class="icon-btn" type="button" data-act="queue-more" aria-label="更多操作">${icon('more')}</button>
        ${isCur ? '' : `<button class="icon-btn" type="button" data-act="queue-remove" aria-label="从队列移除">${icon('x')}</button>`}
      </div>`;
    };
    el.innerHTML = `<div class="drawer-head">
        <div><h2>队列</h2><span class="drawer-sub">来自 ${esc(p.ctxLabel || (cur ? cur.album : '未开始'))}</span></div>
        <button class="icon-btn" type="button" data-act="queue-close" aria-label="关闭队列">${icon('x')}</button>
      </div>
      <div class="drawer-body">
        ${cur ? `<div class="qsection">正在播放</div>${rowHTML(cur.id, p.index, true)}` : ''}
        <div class="qsection">接下来播放<em>${upcoming.length} 首</em></div>
        <div class="qlist">${upcoming.length ? upcoming.map(x => rowHTML(x.id, x.i, false)).join('') : '<div class="qempty">队列里没有更多歌曲</div>'}</div>
      </div>
      <div class="drawer-foot">
        <span class="drawer-note">调整队列不会改动原歌单</span>
        <button class="btn btn-ghost btn-sm" type="button" data-act="queue-clear" ${p.queue.length > 1 ? '' : 'disabled'}>${icon('trash')}<span>清空队列</span></button>
      </div>`;
  }

  /* ---------- 播放页 ---------- */
  function renderNowPlaying(force) {
    const el = document.getElementById('nowplaying');
    el.hidden = !npOpen;
    document.body.classList.toggle('np-open', npOpen);
    if (!npOpen) { el.innerHTML = ''; npSig = ''; return; }
    const p = player.state;
    if (!p.trackId) { npOpen = false; el.hidden = true; document.body.classList.remove('np-open'); return; }
    const busy = ['loading', 'connecting', 'reading', 'transcode'].indexOf(p.stage) >= 0;
    const sig = [p.trackId, busy ? p.stage : 'play', p.error ? p.error.code : '', npLyrics ? 1 : 0, D.lyrics[p.trackId] || ''].join('|');
    if (!force && sig === npSig) { syncPlayButtons(); return; }
    npSig = sig;
    activeLyric = -1;
    lyrFollow = true;
    el.innerHTML = V.nowPlaying(npLyrics);
    requestAnimationFrame(() => { syncLyrics(true); });
  }

  function syncNowPlaying() {
    if (!npOpen) return;
    renderNowPlaying(false);
  }

  function syncPlayButtons() {
    const p = player.state;
    document.querySelectorAll('#player [data-act="toggle"], #nowplaying [data-act="toggle"], #mini [data-act="toggle"]').forEach(b => {
      b.innerHTML = icon(p.playing ? 'pause' : p.stage === 'error' ? 'refresh' : 'play');
      b.setAttribute('aria-label', p.playing ? '暂停' : '播放');
    });
    const st = document.querySelector('[data-np-state]');
    if (st) {
      const busy = ['loading', 'connecting', 'reading', 'transcode'].indexOf(p.stage) >= 0;
      st.innerHTML = (busy ? '<span class="spin"></span>' : '') + (busy ? esc(p.stageText) : p.playing ? '正在播放' : '已暂停');
    }
  }

  function openNowPlaying(lyrics) {
    if (!player.state.trackId) return;
    lastFocus = document.activeElement;
    npOpen = true;
    npLyrics = !!lyrics;
    renderNowPlaying(true);
  }
  function closeNowPlaying() {
    npOpen = false;
    renderNowPlaying(false);
    if (lastFocus && lastFocus.focus) lastFocus.focus();
  }

  /* ---------- 歌词 ---------- */
  function syncLyrics(forceScroll) {
    const scroll = document.querySelector('[data-lyr-scroll]');
    if (!scroll) return;
    const p = player.state;
    const lines = Array.from(scroll.querySelectorAll('.lyr-line'));
    if (!lines.length) return;
    const timed = lines.filter(l => l.dataset.time !== undefined && l.dataset.time !== '' && Number(l.dataset.time) >= 0);
    if (!timed.length) return;
    let idx = -1;
    for (let i = 0; i < timed.length; i++) {
      if (p.position + 0.12 >= Number(timed[i].dataset.time)) idx = i; else break;
    }
    if (idx !== activeLyric || forceScroll) {
      timed.forEach((l, i) => l.classList.toggle('is-active', i === idx));
      activeLyric = idx;
      if (lyrFollow && idx >= 0) centerLine(scroll, timed[idx]);
    }
  }
  function centerLine(scroll, line) {
    const target = line.offsetTop - scroll.clientHeight / 2 + line.offsetHeight / 2;
    lyrAutoAt = performance.now();
    scroll.scrollTo({ top: Math.max(0, target), behavior: reduced.matches ? 'auto' : 'smooth' });
  }
  function showLyricsBack(show) {
    const b = document.querySelector('.lyr-back');
    if (b) b.hidden = !show;
  }

  /* ---------- 逐帧同步 ---------- */
  function syncTick() {
    const p = player.state;
    const dur = p.duration || 0, pos = p.position || 0;
    const pct = dur ? Math.min(100, (pos / dur) * 100) : 0;
    document.querySelectorAll('[data-fill]').forEach(el => { el.style.width = pct + '%'; });
    document.querySelectorAll('[data-elapsed]').forEach(el => { el.textContent = fmtTime(pos); });
    document.querySelectorAll('[data-duration]').forEach(el => { el.textContent = fmtTime(dur); });
    document.querySelectorAll('[data-seek]').forEach(el => el.setAttribute('aria-valuenow', String(Math.round(pos))));
    const mini = document.querySelector('[data-mini-fill]');
    if (mini) mini.style.width = pct + '%';
    const vol = document.querySelector('[data-vol-fill]');
    if (vol) vol.style.width = (p.muted ? 0 : p.volume) * 100 + '%';
    const volBar = document.querySelector('[data-vol]');
    if (volBar) volBar.setAttribute('aria-valuenow', String(Math.round((p.muted ? 0 : p.volume) * 100)));
    syncLyrics(false);
  }

  /* ---------- 合集解析 ---------- */
  function collectFolder(node) {
    let ids = node.trackIds.slice();
    node.children.forEach(c => { ids = ids.concat(collectFolder(c)); });
    return ids;
  }

  function resolveCollection(desc) {
    if (!desc) return null;
    const i = desc.indexOf(':');
    const type = i < 0 ? desc : desc.slice(0, i);
    let arg = i < 0 ? '' : desc.slice(i + 1);
    try { arg = decodeURIComponent(arg); } catch (e) { }
    switch (type) {
      case 'playlist': { const pl = store.playlist(arg); return pl ? { ids: pl.trackIds.slice(), label: pl.name } : null; }
      case 'album': { const al = store.album(arg); return al ? { ids: al.trackIds.slice(), label: al.title } : null; }
      case 'artist': { const a = store.artist(arg); return a ? { ids: store.artistTracks(arg).slice().sort((x, y) => (y.plays || 0) - (x.plays || 0)).map(t => t.id), label: a.name } : null; }
      case 'likes': return { ids: store.state.liked.slice(), label: '我喜欢' };
      case 'recent': return { ids: store.state.history.map(h => h.trackId), label: '最近播放' };
      case 'songs': return { ids: store.sortTracks(D.tracks, arg || 'recent').map(t => t.id), label: '全部歌曲' };
      case 'folder': { const node = store.findFolder(arg); return node ? { ids: collectFolder(node), label: node.name } : null; }
      case 'search': return { ids: store.search(route.params.q || '').tracks.map(t => t.id), label: '搜索：' + (route.params.q || '') };
      default: return null;
    }
  }

  function currentCollectionFrom(el) {
    const holder = el.closest('[data-collection]');
    if (holder) return holder.dataset.collection;
    return '';
  }

  function playRow(el) {
    const row = el.closest('[data-track]');
    if (!row) return;
    const id = row.dataset.track;
    const p = player.state;
    if (p.trackId === id && p.stage !== 'error') {
      player.toggle();
      return;
    }
    const col = resolveCollection(currentCollectionFrom(row));
    const ids = col && col.ids.length ? col.ids : [id];
    const t = store.track(id);
    player.playTrack(id, { queue: ids, ctxLabel: col ? col.label : (t ? t.album : '') });
  }

  function playCollection(el, shuffle) {
    const col = resolveCollection(el.dataset.collection);
    if (!col || !col.ids.length) return;
    if (shuffle) {
      player.playList(col.ids, Math.floor(Math.random() * col.ids.length), col.label, 'shuffle');
    } else {
      player.playList(col.ids, 0, col.label);
    }
  }

  /* ---------- 弹层：曲目菜单 / 歌单菜单 ---------- */
  function trackMenu(anchor) {
    const row = anchor.closest('[data-track]');
    if (!row) return;
    const id = row.dataset.track;
    const t = store.track(id);
    if (!t) return;
    const liked = store.isLiked(id);
    const playlistId = row.dataset.playlist || (row.closest('[data-collection^="playlist:"]') ? row.closest('[data-collection]').dataset.collection.slice(9) : '');
    const items = [
      { label: '下一首播放', icon: 'queue', onClick: () => { player.addNext(id); ui.toast('下一首播放：' + t.title); } },
      { label: '加入歌单…', icon: 'playlistPlus', onClick: () => playlistPicker([id]) },
      { separator: true },
      { label: '查看专辑', icon: 'library', onClick: () => go('#/album/' + t.albumId) },
      { label: '查看歌手', icon: 'user', onClick: () => go('#/artist/' + t.artistId) },
      { label: liked ? '取消喜欢' : '喜欢', icon: liked ? 'heartFill' : 'heart', onClick: () => { store.toggleLike(id).then(on => ui.toast(on ? '已加入我喜欢' : '已取消喜欢')); } },
      { label: '播放信息', icon: 'activity', onClick: () => trackInfo(t) }
    ];
    if (store.state.user.role === 'admin') items.push({ label: '编辑歌词', icon: 'edit', onClick: () => editLyrics(id) });
    if (playlistId && store.state.user.role !== 'guest') items.push({ separator: true }, { label: '从歌单移除', icon: 'x', danger: true, onClick: () => { store.removeFromPlaylist(playlistId, id); ui.toast('已从歌单移除，原文件不受影响'); } });
    if (row.dataset.history) items.push({ separator: true }, { label: '从最近播放移除', icon: 'x', danger: true, onClick: () => { store.removeHistory(id); ui.toast('已从最近播放移除'); } });
    ui.menu(anchor, items, { align: 'right' });
  }

  function trackInfo(t) {
    if (!t) return;
    const al = store.album(t.albumId);
    const current = t.needsTranscode && store.state.prefs.quality !== 'original' ? `${t.format} → MP3（兼容副本）` : `${t.format}（直接播放）`;
    ui.modal({
      title: '播放信息',
      html: `<dl class="info-list">
        <div><dt>曲目</dt><dd>${esc(t.title)} — ${esc(t.artist)}</dd></div>
        <div><dt>专辑</dt><dd>${esc(t.album)}${al && al.year ? ' · ' + al.year : ''}</dd></div>
        <div><dt>原格式</dt><dd>${esc(t.format)} · ${esc(t.quality)} · ${t.bitrate ? t.bitrate + ' kbps' : ''}${t.sampleRate ? ' · ' + t.sampleRate + ' Hz' : ''}${t.bits ? ' · ' + t.bits + ' bit' : ''}</dd></div>
        <div><dt>当前播放格式</dt><dd>${esc(current)}</dd></div>
        <div><dt>文件大小</dt><dd>${t.size ? (t.size / 1048576).toFixed(1) + ' MB' : '—'}</dd></div>
        <div><dt>曲源</dt><dd>${t.source === 'webdav' ? 'WebDAV' : '本地目录'} · ${esc(t.sourceName || '')}</dd></div>
        <div><dt>入库时间</dt><dd>${esc(t.added || '—')} · 播放 ${t.plays || 0} 次</dd></div>
        <div><dt>位置</dt><dd class="mono">${esc(t.path)}</dd></div>
      </dl>`
    });
  }

  function editLyrics(id) {
    const t = store.track(id);
    if (!t) return;
    api.get('/api/tracks/' + encodeURIComponent(id) + '/lyrics').then(res => {
      ui.modal({
        title: '编辑歌词 · ' + t.title,
        size: 'lg',
        html: `<label class="field"><span class="field-label">LRC 或纯文本歌词（保存后立即生效，不修改原始音乐文件）</span>
            <textarea id="lyr-edit" class="ta" rows="14" spellcheck="false" placeholder="[00:00.00] 歌词内容…">${esc((res && res.content) || '')}</textarea></label>
          <label class="field"><span class="field-label">或从本地选择 .lrc / .txt 文件</span><input id="lyr-file" type="file" accept=".lrc,.txt,text/plain"></label>
          <p class="hint">留空保存会清除手动歌词，恢复使用同目录歌词文件或内嵌歌词。</p>`,
        actions: [{ label: '取消' }, {
          label: '保存', kind: 'primary', onClick(wrap) {
            const content = wrap.querySelector('#lyr-edit').value;
            api.put('/api/tracks/' + encodeURIComponent(id) + '/lyrics', { content })
              .then(r => {
                D.setLyrics(id, (r && r.content) || '');
                ui.toast('歌词已保存');
                if (player.state.trackId === id) { if (npOpen) renderNowPlaying(true); scheduleRefresh(true); }
              })
              .catch(e => ui.toast(e.message || '保存失败', { kind: 'warn' }));
          }
        }],
        onMount(wrap) {
          const file = wrap.querySelector('#lyr-file');
          file.addEventListener('change', () => {
            const f = file.files && file.files[0];
            if (!f) return;
            if (f.size > 512 * 1024) { ui.toast('歌词文件过大（上限 512 KB）', { kind: 'warn' }); return; }
            const fr = new FileReader();
            fr.onload = () => { wrap.querySelector('#lyr-edit').value = String(fr.result || ''); ui.toast('已读入 ' + f.name + '，记得点击保存'); };
            fr.readAsText(f);
          });
        }
      });
    }).catch(e => ui.toast(e.message || '读取歌词失败', { kind: 'warn' }));
  }

  function playlistPicker(ids) {
    const pls = store.state.playlists;
    ui.modal({
      title: '加入歌单',
      html: `<div class="pick-list">${pls.map(p => `<button class="pick-row" type="button" data-pl="${p.id}"><span class="pick-cover">${V.plCover(p)}</span><span class="pick-main"><span class="pick-title">${esc(p.name)}</span><span class="pick-sub">${p.trackIds.length} 首</span></span></button>`).join('')}</div>
        <div class="pick-new"><button class="btn btn-ghost" type="button" data-new>${icon('plus')}<span>新建歌单并添加</span></button></div>`,
      onMount(wrap, close) {
        wrap.querySelectorAll('[data-pl]').forEach(b => b.addEventListener('click', () => {
          const pl = store.playlist(b.dataset.pl);
          close();
          store.addToPlaylist(b.dataset.pl, ids).then(r => {
            if (r.error) return;
            ui.toast(r.dup && !r.added ? `「${pl.name}」里已经有这首歌了` : `已加入「${pl.name}」` + (r.dup ? `，跳过 ${r.dup} 首重复` : ''), { kind: r.dup && !r.added ? 'warn' : '' });
          });
        }));
        wrap.querySelector('[data-new]').addEventListener('click', () => {
          close();
          newPlaylistModal((pl) => {
            store.addToPlaylist(pl.id, ids).then(r => {
              ui.toast(`已新建「${pl.name}」并加入 ${r.added} 首`);
              go('#/playlist/' + pl.id);
            });
          });
        });
      }
    });
  }

  function newPlaylistModal(after) {
    ui.modal({
      title: '新建歌单',
      html: `<label class="field"><span class="field-label">歌单名称</span><input id="new-pl-name" type="text" maxlength="40" placeholder="例如：周末早晨" autofocus></label>`,
      actions: [
        { label: '取消' },
        {
          label: '创建', kind: 'primary', onClick(wrap) {
            const v = wrap.querySelector('#new-pl-name').value.trim();
            if (!v) { ui.toast('请输入歌单名称', { kind: 'warn' }); return false; }
            store.createPlaylist(v).then(pl => {
              if (!pl) return;
              ui.toast('已创建歌单「' + pl.name + '」');
              if (after) after(pl); else go('#/playlist/' + pl.id);
            });
          }
        }
      ]
    });
  }

  function playlistMenu(anchor, id) {
    const pl = store.playlist(id);
    if (!pl) return;
    ui.menu(anchor, [
      { label: '重命名', icon: 'edit', onClick: () => renamePlaylist(id) },
      { label: '修改简介', icon: 'lyrics', onClick: () => descPlaylist(id) },
      { label: '更换封面', icon: 'image', onClick: () => coverPlaylist(id) },
      { separator: true },
      { label: '删除歌单', icon: 'trash', danger: true, onClick: () => deletePlaylist(id) }
    ], { align: 'right' });
  }

  function renamePlaylist(id) {
    const pl = store.playlist(id);
    ui.modal({
      title: '重命名歌单',
      html: `<label class="field"><span class="field-label">歌单名称</span><input id="rename-pl" type="text" maxlength="40" value="${esc(pl.name)}" autofocus></label>`,
      actions: [{ label: '取消' }, { label: '保存', kind: 'primary', onClick(wrap) { const v = wrap.querySelector('#rename-pl').value.trim(); if (!v) { ui.toast('名称不能为空', { kind: 'warn' }); return false; } store.renamePlaylist(id, v).then(r => { if (r) ui.toast('已重命名'); }); } }]
    });
  }

  function descPlaylist(id) {
    const pl = store.playlist(id);
    ui.modal({
      title: '修改简介',
      html: `<label class="field"><span class="field-label">一句话简介</span><input id="desc-pl" type="text" maxlength="60" value="${esc(pl.desc || '')}" placeholder="例如：末班车、海风、还没说完的话" autofocus></label>`,
      actions: [{ label: '取消' }, { label: '保存', kind: 'primary', onClick(wrap) { store.setPlaylistDesc(id, wrap.querySelector('#desc-pl').value.trim()).then(r => { if (r) ui.toast('简介已更新'); }); } }]
    });
  }

  function coverPlaylist(id) {
    const pl = store.playlist(id);
    ui.modal({
      title: '更换封面',
      size: 'lg',
      html: `<div class="cover-pick">
          <button class="cover-opt${pl.cover && pl.cover.type === 'mosaic' ? ' is-on' : ''}" type="button" data-cover="mosaic"><span class="cover-opt-art">${V.plCover({ cover: { type: 'mosaic', albumIds: pl.trackIds.slice(0, 4).map(tid => (store.track(tid) || {}).albumId).filter(Boolean) } })}</span><span>自动拼贴</span></button>
          ${D.albums.map(a => `<button class="cover-opt${pl.cover && pl.cover.type === 'album' && pl.cover.albumId === a.id ? ' is-on' : ''}" type="button" data-cover="album" data-album="${a.id}"><span class="cover-opt-art">${V.cover(a)}</span><span>${esc(a.title)}</span></button>`).join('')}
        </div>`,
      onMount(wrap, close) {
        wrap.querySelectorAll('[data-cover]').forEach(b => b.addEventListener('click', () => {
          if (b.dataset.cover === 'mosaic') {
            store.setPlaylistCover(id, { type: 'mosaic' }).then(r => { if (r) ui.toast('封面已更新'); });
          } else {
            store.setPlaylistCover(id, { type: 'album', albumId: b.dataset.album }).then(r => { if (r) ui.toast('封面已更新'); });
          }
          close();
        }));
      }
    });
  }

  function deletePlaylist(id) {
    const pl = store.playlist(id);
    ui.confirm({ title: '删除歌单', text: `确定删除「${pl.name}」吗？歌单里的歌曲不会从曲库或磁盘删除。`, confirmLabel: '删除', danger: true }).then(ok => {
      if (!ok) return;
      store.deletePlaylist(id).then(done => {
        if (!done) return;
        ui.toast('已删除歌单');
        go('#/home');
      });
    });
  }

  function addSongsModal(plId) {
    const pl = store.playlist(plId);
    if (!pl) return;
    const selected = new Set();
    const renderList = (q) => {
      const list = D.tracks.filter(t => !q || store.norm(t.title + ' ' + t.artist + ' ' + t.album).indexOf(store.norm(q)) >= 0);
      return list.slice(0, 300).map(t => `<label class="pick-track${selected.has(t.id) ? ' is-on' : ''}"><input type="checkbox" value="${t.id}" ${selected.has(t.id) ? 'checked' : ''} ${pl.trackIds.indexOf(t.id) >= 0 ? 'disabled' : ''}>
          <img src="${art.cover(store.album(t.albumId))}" alt=""><span class="pick-track-main"><span>${esc(t.title)}</span><em>${esc(t.artist)} · ${esc(t.album)}${pl.trackIds.indexOf(t.id) >= 0 ? ' · 已在歌单' : ''}</em></span></label>`).join('') || '<div class="qempty">没有匹配的歌曲</div>';
    };
    ui.modal({
      title: '添加歌曲到「' + pl.name + '」',
      size: 'lg',
      html: `<div class="picker">
          <div class="picker-search"><span class="search-ico">${icon('search')}</span><input id="pick-q" type="search" placeholder="搜索歌曲、歌手或专辑" autocomplete="off"></div>
          <div class="picker-list" id="pick-list">${renderList('')}</div>
        </div>
        <div class="picker-foot">已选 <b id="pick-count">0</b> 首</div>`,
      actions: [{ label: '取消' }, {
        label: '添加所选', kind: 'primary', onClick(wrap) {
          if (!selected.size) { ui.toast('还没有选择歌曲', { kind: 'warn' }); return false; }
          store.addToPlaylist(plId, Array.from(selected)).then(r => {
            if (r.error) return;
            ui.toast(`已添加 ${r.added} 首` + (r.dup ? `，跳过 ${r.dup} 首重复` : ''));
          });
        }
      }],
      onMount(wrap) {
        const listEl = wrap.querySelector('#pick-list'), countEl = wrap.querySelector('#pick-count');
        const bind = () => listEl.querySelectorAll('input[type=checkbox]').forEach(cb => cb.addEventListener('change', () => {
          if (cb.checked) selected.add(cb.value); else selected.delete(cb.value);
          cb.closest('.pick-track').classList.toggle('is-on', cb.checked);
          countEl.textContent = selected.size;
        }));
        bind();
        wrap.querySelector('#pick-q').addEventListener('input', (e) => { listEl.innerHTML = renderList(e.target.value); bind(); });
      }
    });
  }

  /* ---------- 账号 ---------- */
  function userMenu(anchor) {
    const s = store.state;
    const role = s.user.role === 'admin' ? '管理员' : s.user.role === 'guest' ? '访客' : '成员';
    const items = [
      { heading: (s.user.name || s.user.username) + ' · ' + role },
      { label: '设置', icon: 'settings', onClick: () => go('#/settings') },
      { label: '修改密码', icon: 'lock', onClick: changePassword }
    ];
    if (s.user.role === 'admin') items.push({ label: '管理后台', icon: 'shield', onClick: () => { location.href = 'admin.html'; } });
    items.push({ separator: true }, { label: '退出登录', icon: 'logout', danger: true, onClick: logout });
    ui.menu(anchor, items, { align: 'right' });
  }

  function changePassword() {
    ui.modal({
      title: '修改密码',
      html: `<label class="field"><span class="field-label">当前密码</span><input id="pw-old" type="password" autocomplete="current-password" autofocus></label>
        <label class="field"><span class="field-label">新密码</span><input id="pw-new" type="password" autocomplete="new-password" placeholder="至少 8 位，含字母和数字"></label>
        <label class="field"><span class="field-label">再次输入新密码</span><input id="pw-new2" type="password" autocomplete="new-password"></label>`,
      actions: [{ label: '取消' }, {
        label: '保存', kind: 'primary', onClick(wrap) {
          const oldPassword = wrap.querySelector('#pw-old').value;
          const newPassword = wrap.querySelector('#pw-new').value;
          const again = wrap.querySelector('#pw-new2').value;
          if (!oldPassword || !newPassword) { ui.toast('请填写当前密码和新密码', { kind: 'warn' }); return false; }
          if (newPassword !== again) { ui.toast('两次输入的新密码不一致', { kind: 'warn' }); return false; }
          api.post('/api/auth/password', { oldPassword, newPassword })
            .then(() => ui.toast('密码已修改，其他设备的会话已失效'))
            .catch(e => ui.toast(e.message || '修改失败', { kind: 'warn' }));
        }
      }]
    });
  }

  function logout() {
    ui.confirm({ title: '退出登录', text: '退出后需要重新输入用户名和密码。歌单、收藏与播放进度都保存在服务器，不会丢失。', confirmLabel: '退出', danger: true }).then(ok => {
      if (!ok) return;
      store.logout().then(() => { location.href = 'index.html'; location.reload(); });
    });
  }

  /* ---------- 事件 ---------- */
  function onAction(act, el, e) {
    switch (act) {
      case 'toggle': player.toggle(); break;
      case 'next': player.next(); break;
      case 'prev': player.prev(); break;
      case 'mode': player.cycleMode(); ui.toast('播放模式：' + player.MODE_LABEL[player.state.mode]); break;
      case 'mute': player.toggleMute(); break;
      case 'like': { const on = store.isLiked(el.dataset.id); store.toggleLike(el.dataset.id).then(state => ui.toast(state ? '已加入我喜欢' : '已取消喜欢')); break; }
      case 'play-row': playRow(el); break;
      case 'play-collection': playCollection(el, false); break;
      case 'shuffle-collection': playCollection(el, true); break;
      case 'banner-play': { const al = D.albums.slice().sort((a, b) => String(b.added).localeCompare(String(a.added)))[0]; if (al) player.playList(al.trackIds.slice(), 0, al.title); break; }
      case 'banner-toggle': player.toggle(); break;
      case 'banner-retry': player.retry(); break;
      case 'track-menu': trackMenu(el); break;
      case 'new-playlist': newPlaylistModal(); break;
      case 'library-menu': {
        const tab = route.params.tab || 'songs';
        const sort = route.params.sort || 'recent';
        const items = [{ label: '目录浏览', icon: 'folder', onClick: () => go('#/folders?path=' + encodeURIComponent('/音乐')) }];
        if (tab === 'songs' || tab === 'albums') {
          items.push({ separator: true }, { heading: '排序方式' });
          const opts = tab === 'songs' ? [['recent', '最近添加'], ['title', '名称'], ['album', '专辑曲序']] : [['recent', '最近添加'], ['title', '名称']];
          opts.forEach(o => items.push({ label: o[1], icon: sort === o[0] ? 'check' : '', onClick: () => go(`#/library?tab=${tab}&sort=${o[0]}`) }));
        }
        if (tab === 'playlists') items.push({ separator: true }, { label: '新建歌单', icon: 'plus', onClick: () => newPlaylistModal() });
        ui.menu(el, items, { align: 'right' });
        break;
      }
      case 'add-songs': addSongsModal(el.dataset.id); break;
      case 'playlist-menu': playlistMenu(el, el.dataset.id); break;
      case 'np-retry': player.retry(); break;
      case 'np-open': openNowPlaying(el.dataset.lyrics === '1'); break;
      case 'np-close': closeNowPlaying(); break;
      case 'np-queue': queueOpen = true; renderQueue(); break;
      case 'np-lyrics-toggle': npLyrics = !npLyrics; renderNowPlaying(true); break;
      case 'np-more': {
        const t = store.track(player.state.trackId);
        const items = [
          { label: '加入歌单…', icon: 'playlistPlus', onClick: () => playlistPicker([player.state.trackId]) },
          { label: '下一首播放', icon: 'queue', onClick: () => { player.addNext(player.state.trackId); ui.toast('下一首播放'); } },
          { label: '播放信息', icon: 'activity', onClick: () => trackInfo(t) }
        ];
        if (store.state.user.role === 'admin') items.push({ label: '编辑歌词', icon: 'edit', onClick: () => editLyrics(player.state.trackId) });
        ui.menu(el, items, { align: 'right' });
        break;
      }
      case 'np-info': trackInfo(store.track(player.state.trackId)); break;
      case 'lyr-offset': {
        const t = store.track(player.state.trackId);
        if (!t) break;
        const cur = store.state.offsets[t.id] || 0;
        const next = Math.max(-10, Math.min(10, cur + Number(el.dataset.delta)));
        store.setPrefs({ offsets: { [t.id]: next } });
        activeLyric = -1; lyrFollow = true; renderNowPlaying(true);
        ui.toast('歌词偏移 ' + (next > 0 ? '+' : '') + next.toFixed(1) + ' 秒');
        break;
      }
      case 'lyr-seek': {
        if (el.dataset.time === undefined || el.dataset.time === '') break;
        const time = Number(el.dataset.time);
        if (!isFinite(time) || time < 0) break;
        player.seek(time); lyrFollow = true; showLyricsBack(false); break;
      }
      case 'lyr-follow': { lyrFollow = true; showLyricsBack(false); activeLyric = -1; syncLyrics(true); break; }
      case 'queue-close': queueOpen = false; renderQueue(); break;
      case 'queue-clear': ui.confirm({ title: '清空队列', text: '只保留正在播放的歌曲，原歌单不会被改动。', confirmLabel: '清空', danger: true }).then(ok => { if (ok) { player.clearQueue(); ui.toast('队列已清空'); } }); break;
      case 'queue-play': { const row = el.closest('[data-qindex]'); const i = Number(row.dataset.qindex); player.playTrack(player.state.queue[i], { queue: player.state.queue.slice(), ctxLabel: player.state.ctxLabel }); break; }
      case 'queue-remove': { const row = el.closest('[data-qindex]'); player.removeAt(Number(row.dataset.qindex)); break; }
      case 'queue-more': {
        const row = el.closest('[data-qindex]'); const i = Number(row.dataset.qindex);
        ui.menu(el, [
          { label: '立即播放', icon: 'play', onClick: () => player.playTrack(player.state.queue[i], { queue: player.state.queue.slice(), ctxLabel: player.state.ctxLabel }) },
          { label: '上移', icon: 'sort', disabled: i <= player.state.index + 1, onClick: () => player.moveAt(i, i - 1) },
          { label: '下移', icon: 'sort', disabled: i >= player.state.queue.length - 1, onClick: () => player.moveAt(i, i + 1) },
          { separator: true },
          { label: '从队列移除', icon: 'x', danger: true, onClick: () => player.removeAt(i) }
        ], { align: 'right' });
        break;
      }
      case 'theme-cycle': { const order = ['system', 'dark', 'light']; const next = order[(order.indexOf(store.state.prefs.theme) + 1) % order.length]; store.setPrefs({ theme: next }); ui.toast('主题：' + ({ system: '跟随系统', dark: '深色', light: '浅色' })[next]); break; }
      case 'set-theme': store.setPrefs({ theme: el.dataset.value }); break;
      case 'user-menu': userMenu(el); break;
      case 'change-password': changePassword(); break;
      case 'reload-data': api.get('/api/bootstrap').then(boot => { store.applyBootstrap(boot); ui.toast('已刷新曲库数据'); }).catch(err => ui.toast(err.message || '刷新失败', { kind: 'warn' })); break;
      case 'set-quality': store.setPrefs({ quality: el.dataset.value }); ui.toast('音质策略：' + ({ auto: '自动', original: '优先原音质', compatible: '优先兼容' })[el.dataset.value]); break;
      case 'toggle-prefetch': store.setPrefs({ prefetch: !store.state.prefs.prefetch }); ui.toast(store.state.prefs.prefetch ? '已开启预取下一首' : '已关闭预取下一首'); break;
      case 'take-device': {
        const dev = store.state.devices.find(d => d.id === el.dataset.id);
        store.applyDevice(el.dataset.id).then(ok => {
          if (!ok) return;
          player.syncFromStore();
          player.toggle();
          const t = store.track(store.state.progress.trackId);
          if (dev && t) ui.toast('已接续 ' + dev.name + ' 的进度：' + t.title + ' ' + fmtTime(store.state.progress.position));
        });
        break;
      }
      case 'clear-history': ui.confirm({ title: '清空最近播放', text: '只清空个人播放历史，不会影响收藏、歌单和曲库。', confirmLabel: '清空', danger: true }).then(ok => { if (ok) { store.clearHistory(); ui.toast('已清空最近播放'); } }); break;
      case 'logout': logout(); break;
      case 'load-more': songsLimit += 80; scheduleRefresh(true); break;
      case 'search-clear': { const input = document.getElementById('global-search'); if (input) { input.value = ''; input.focus(); } if (route.name === 'search') go('#/search'); break; }
      case 'clear-searches': recentSearches = []; writeJSON('yumusic.v3.searches', []); scheduleRefresh(true); break;
      case 'back': history.length > 1 ? history.back() : go('#/home'); break;
      case 'volume': { const r = el.getBoundingClientRect(); player.setVolume((e.clientX - r.left) / r.width); break; }
      default: break;
    }
  }

  function bind() {
    document.addEventListener('click', (e) => {
      const el = e.target.closest('[data-act]');
      if (!el) return;
      if (el.disabled) return;
      // 行内链接（如专辑名）优先于整行的播放动作
      const link = e.target.closest('a[href]');
      if (link && link !== el && el.contains(link)) return;
      const act = el.dataset.act;
      if (el.tagName === 'A') e.preventDefault();
      onAction(act, el, e);
    });

    document.addEventListener('keydown', (e) => {
      const tag = (e.target.tagName || '').toLowerCase();
      const typing = tag === 'input' || tag === 'textarea' || tag === 'select' || e.target.isContentEditable;
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        const input = document.getElementById('global-search');
        if (input) { if (getComputedStyle(input).display === 'none') { go('#/search'); } else { input.focus(); input.select(); } }
        return;
      }
      if (typing) {
        if (e.key === 'Enter' && e.target.id === 'global-search') { e.preventDefault(); e.target.blur(); }
        return;
      }
      if (e.key === 'Escape') {
        if (document.getElementById('layer').hidden === false) return;
        if (queueOpen) { queueOpen = false; renderQueue(); return; }
        if (npOpen) { closeNowPlaying(); return; }
        ui.closeMenu();
        return;
      }
      if (e.key === ' ' || e.code === 'Space') {
        if (e.target.closest('button, a')) return;
        e.preventDefault(); player.toggle();
        return;
      }
      if (e.key === 'ArrowRight') { e.preventDefault(); player.seek(player.state.position + (e.shiftKey ? 15 : 5)); }
      if (e.key === 'ArrowLeft') { e.preventDefault(); player.seek(player.state.position - (e.shiftKey ? 15 : 5)); }
    });

    document.addEventListener('change', (e) => {
      const el = e.target.closest('[data-act]');
      if (!el) return;
      if (el.dataset.act === 'sort-select') {
        const tab = route.params.tab || 'songs';
        const p = new URLSearchParams();
        p.set('tab', tab); p.set('sort', el.value);
        ['genre', 'year', 'source'].forEach(k => { if (route.params[k]) p.set(k, route.params[k]); });
        go('#/library?' + p.toString());
      }
      if (el.dataset.act === 'filter-select') {
        const p = new URLSearchParams();
        p.set('tab', 'songs'); p.set('sort', route.params.sort || 'recent');
        ['genre', 'year', 'source'].forEach(k => {
          const v = k === el.dataset.key ? el.value : (route.params[k] || '');
          if (v) p.set(k, v);
        });
        go('#/library?' + p.toString());
      }
      if (el.dataset.act === 'cache-limit') { store.setPrefs({ cacheLimit: Number(el.value) }); }
    });
    document.addEventListener('input', (e) => {
      const el = e.target.closest('[data-act]');
      if (el && el.dataset.act === 'cache-limit') { const out = el.parentElement.querySelector('output'); if (out) out.textContent = el.value + ' GB'; }
    });

    /* 顶部搜索 */
    document.addEventListener('input', (e) => {
      if (e.target.id !== 'global-search') return;
      const v = e.target.value;
      e.target.parentElement.classList.toggle('has-value', !!v);
      const clr = e.target.parentElement.querySelector('.search-clear');
      if (clr) clr.hidden = !v;
      clearTimeout(searchTimer);
      searchTimer = setTimeout(() => {
        const q = v.trim();
        const target = q ? '#/search?q=' + encodeURIComponent(q) : '#/search';
        if (route.name === 'search' && (route.params.q || '') === q) return;
        go(target);
      }, 240);
    });
    document.addEventListener('submit', (e) => {
      if (e.target.matches('[data-search-form]')) {
        e.preventDefault();
        const input = e.target.querySelector('input');
        const q = input.value.trim();
        if (q) { pushSearch(q); go('#/search?q=' + encodeURIComponent(q)); }
      }
    });

    /* 进度条与音量键盘 */
    document.addEventListener('keydown', (e) => {
      const bar = e.target.closest && e.target.closest('[data-seek]');
      if (bar && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
        e.preventDefault();
        player.seek(player.state.position + (e.key === 'ArrowRight' ? 5 : -5));
      }
      const vol = e.target.closest && e.target.closest('[data-vol]');
      if (vol && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
        e.preventDefault();
        player.setVolume(player.state.volume + (e.key === 'ArrowRight' ? 0.05 : -0.05));
      }
    });

    /* 点击进度条定位 */
    document.addEventListener('click', (e) => {
      const bar = e.target.closest('[data-seek]');
      if (!bar || e.target.closest('[data-act]')) return;
      const r = bar.getBoundingClientRect();
      const ratio = Math.max(0, Math.min(1, (e.clientX - r.left) / r.width));
      player.seek(ratio * (player.state.duration || 0));
    });

    /* 歌词手动滚动 → 暂停跟随 */
    document.addEventListener('scroll', (e) => {
      const el = e.target;
      if (!el.matches || !el.matches('[data-lyr-scroll]')) return;
      if (performance.now() - lyrAutoAt < 700) return;
      if (lyrFollow) { lyrFollow = false; showLyricsBack(true); }
    }, true);
    document.addEventListener('wheel', (e) => {
      if (e.target.closest && e.target.closest('[data-lyr-scroll]')) { if (lyrFollow) { lyrFollow = false; showLyricsBack(true); } }
    }, { passive: true });
    document.addEventListener('touchmove', (e) => {
      if (e.target.closest && e.target.closest('[data-lyr-scroll]')) { if (lyrFollow) { lyrFollow = false; showLyricsBack(true); } }
    }, { passive: true });

    /* 拖拽排序（歌单与队列） */
    document.addEventListener('dragstart', (e) => {
      const row = e.target.closest && e.target.closest('.trow.can-drag, .qrow');
      if (!row) return;
      const list = row.closest('.tlist, .qlist');
      if (!list) return;
      const rows = Array.from(list.children).filter(el => el.matches('.trow, .qrow'));
      drag = { list, from: rows.indexOf(row), to: rows.indexOf(row), kind: row.classList.contains('qrow') ? 'queue' : 'playlist' };
      row.classList.add('dragging');
      try { e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', String(drag.from)); } catch (err) { }
    });
    document.addEventListener('dragover', (e) => {
      if (!drag) return;
      const list = e.target.closest && e.target.closest('.tlist, .qlist');
      if (!list || list !== drag.list) return;
      e.preventDefault();
      const rows = Array.from(list.children).filter(el => el.matches('.trow, .qrow'));
      rows.forEach(r => r.classList.remove('drop-before', 'drop-after'));
      const row = e.target.closest('.trow, .qrow');
      if (!row) return;
      const rect = row.getBoundingClientRect();
      const after = e.clientY > rect.top + rect.height / 2;
      const idx = rows.indexOf(row);
      drag.to = after ? idx + 1 : idx;
      row.classList.add(after ? 'drop-after' : 'drop-before');
    });
    document.addEventListener('drop', (e) => {
      if (!drag) return;
      e.preventDefault();
      finishDrag();
    });
    document.addEventListener('dragend', () => { cleanupDrag(); });

    window.addEventListener('hashchange', () => {
      scrollMem[routeKey(route)] = window.scrollY;
      const next = parseHash();
      route = next;
      pushSearchIfNeeded();
      renderRoute(false);
      const prevY = scrollMem[routeKey(route)];
      if (prevY) requestAnimationFrame(() => window.scrollTo(0, prevY));
      document.getElementById('nowplaying').hidden = true;
      npOpen = false; document.body.classList.remove('np-open');
      if (queueOpen) { queueOpen = false; renderQueue(); }
    });

    window.addEventListener('ym:unauthorized', () => { showLogin(); });
    window.addEventListener('pagehide', () => { store.flushProgressBeacon(); });
    document.addEventListener('visibilitychange', () => { if (document.hidden) store.flushProgressBeacon(); });
  }

  function finishDrag() {
    if (!drag) return;
    const { list, from, to, kind } = drag;
    const final = to > from ? to - 1 : to;
    if (final !== from) {
      if (kind === 'queue') player.moveAt(from, final);
      else {
        const desc = list.dataset.collection || '';
        if (desc.indexOf('playlist:') === 0) store.reorderPlaylist(desc.slice(9), from, final);
      }
    }
    cleanupDrag();
  }
  function cleanupDrag() {
    if (!drag) return;
    Array.from(drag.list.children).forEach(r => r.classList.remove('dragging', 'drop-before', 'drop-after'));
    drag = null;
  }

  /* 搜索历史 */
  function pushSearch(q) {
    recentSearches = [q].concat(recentSearches.filter(x => x !== q)).slice(0, 8);
    writeJSON('yumusic.v3.searches', recentSearches);
  }
  function pushSearchIfNeeded() {
    if (route.name === 'search' && route.params.q) {
      if (recentSearches[0] !== route.params.q) pushSearch(route.params.q);
    }
  }

  /* ---------- 初始化 ---------- */
  function start() {
    if (started) return;
    started = true;
    hideLogin();
    recentSearches = readJSON('yumusic.v3.searches', []);
    player.init();
    applyTheme();
    document.getElementById('sidebar').innerHTML = sidebarHTML();
    document.getElementById('topbar').innerHTML = topbarHTML();
    document.getElementById('mobilenav').innerHTML = mobilenavHTML();
    document.getElementById('layer').hidden = true;
    renderSidePlaylists();
    bind();

    player.onChange(() => { scheduleRefresh(true); });
    player.onTick(() => { syncTick(); });
    store.subscribe(() => { applyTheme(); scheduleRefresh(true); });
    mq.addEventListener('change', () => { if (store.state.prefs.theme === 'system') applyTheme(); });

    route = parseHash();
    renderRoute(false);
    refresh();
  }

  function titleFor() {
    const n = route.name;
    const names = { home: '现在听', library: '音乐库', search: '搜索', likes: '我喜欢', recent: '最近播放', settings: '设置', me: '我的', folders: '目录浏览' };
    const site = (D.settings && D.settings.siteName) || '宇见音乐';
    return (names[n] || '') ? names[n] + ' · ' + site : site;
  }

  function boot() {
    api.get('/api/auth/me')
      .then(() => api.get('/api/bootstrap'))
      .then(bootData => {
        store.applyBootstrap(bootData);
        start();
      })
      .catch(err => {
        if (err && (err.status === 401 || err.code === 'unauthorized')) { showLogin(); return; }
        // 服务器不可用：显示明确的错误而不是空白页
        document.getElementById('view').innerHTML = `<div class="page"><div class="empty"><img class="empty-mark" src="assets/icons/yumusic-mark.svg" alt=""><h2>无法连接服务器</h2><p>${esc((err && err.message) || '请检查网络后重试')}</p><button class="btn btn-primary btn-lg" type="button" onclick="location.reload()">重新加载</button></div></div>`;
      });
  }

  return { init: boot, go, refresh, pushSearch, get recentSearches() { return recentSearches; }, get route() { return route; }, get songsLimit() { return songsLimit; }, set songsLimit(v) { songsLimit = v; } };
})();

document.addEventListener('DOMContentLoaded', () => { YM.app.init(); });
