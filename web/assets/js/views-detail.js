/* YuMusic 3.0 — 详情与设置视图（歌单 / 专辑 / 歌手 / 设置 / 我的 / 播放页） */
window.YM = window.YM || {};

YM.views = YM.views || {};

(function (V) {
  const { esc, icon, fmtTime, fmtRel, fmtDay, fmtTotal, switchHTML } = YM.ui;
  const store = YM.store, player = YM.player, D = YM.data, art = YM.art;
  const album = (id) => store.album(id);

  function parseLrc(text) {
    const raw = String(text || '').replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n');
    const timed = [];
    let hasTime = false;
    raw.split('\n').forEach(line => {
      const tags = [...line.matchAll(/\[(\d+):(\d+(?:\.\d+)?)\]/g)];
      if (!tags.length) return;
      hasTime = true;
      const content = line.replace(/\[[^\]]+\]/g, '').trim();
      tags.forEach(t => timed.push({ time: Number(t[1]) * 60 + parseFloat(t[2]), text: content }));
    });
    if (hasTime) return timed.sort((a, b) => a.time - b.time);
    // 普通文本歌词（无时间标签）：逐行展示，不参与逐句高亮。
    const plain = [];
    raw.split('\n').forEach(line => {
      let s = line.trim();
      if (!s) return;
      if (/^\[[a-zA-Z#]+:[^\]]*\]$/.test(s)) return;
      s = s.replace(/^\[[a-zA-Z#]+:[^\]]*\]\s*/, '').trim();
      if (s) plain.push({ time: -1, text: s });
    });
    return plain;
  }

  function notFound(msg) {
    return `<div class="page"><div class="empty empty-sm"><h2>${esc(msg || '没有找到这个页面')}</h2><p>它可能已被删除，或者链接不完整。</p><a class="btn btn-primary" href="#/home">回到现在听</a></div></div>`;
  }

  /* ---------- 歌单详情 ---------- */
  V.playlist = function (params) {
    const pl = store.playlist(params.id);
    if (!pl) return notFound('这个歌单不存在');
    const list = store.playlistTracks(pl);
    const rows = list.length
      ? `<div class="tlist" data-collection="playlist:${pl.id}">${list.map((t, i) => V.trackRow(t, { index: i, playlist: pl.id, drag: true })).join('')}</div>`
      : `<div class="empty empty-sm"><h2>歌单还是空的</h2><p>从音乐库里挑几首歌加进来，或者用下面的按钮批量添加。</p><button class="btn btn-primary" type="button" data-act="add-songs" data-id="${pl.id}">${icon('plus')}<span>添加歌曲</span></button></div>`;
    return `<div class="page page-playlist">
      <div class="hero">
        <div class="hero-art">${V.plCover(pl)}</div>
        <div class="hero-body">
          <div class="eyebrow">歌单</div>
          <h1 class="hero-title">${esc(pl.name)}</h1>
          ${pl.desc ? `<p class="hero-sub">${esc(pl.desc)}</p>` : ''}
          <p class="hero-meta">${list.length} 首${list.length ? ' · ' + fmtTotal(store.playlistDuration(pl)) : ''} · 由 ${esc(store.state.user.name)} 创建</p>
          <div class="hero-actions">
            <button class="btn btn-primary btn-lg" type="button" data-act="play-collection" data-collection="playlist:${pl.id}" ${list.length ? '' : 'disabled'}>${icon('play')}<span>播放全部</span></button>
            <button class="btn btn-ghost btn-lg" type="button" data-act="shuffle-collection" data-collection="playlist:${pl.id}" ${list.length ? '' : 'disabled'}>${icon('shuffle')}<span>随机播放</span></button>
            <button class="btn btn-ghost btn-lg" type="button" data-act="add-songs" data-id="${pl.id}">${icon('plus')}<span>添加歌曲</span></button>
            <button class="icon-btn hero-more" type="button" data-act="playlist-menu" data-id="${pl.id}" aria-label="歌单操作">${icon('more')}</button>
          </div>
        </div>
      </div>
      ${rows}
    </div>`;
  };

  /* ---------- 专辑详情 ---------- */
  V.album = function (params) {
    const al = album(params.id);
    if (!al) return notFound('这张专辑不存在');
    const list = al.trackIds.map(id => store.track(id));
    return `<div class="page">
      <div class="hero">
        <div class="hero-art">${V.cover(al)}</div>
        <div class="hero-body">
          <div class="eyebrow">专辑</div>
          <h1 class="hero-title">${esc(al.title)}</h1>
          <p class="hero-meta"><a class="link-inline" href="#/artist/${al.artistId}">${esc(al.artist)}</a> · ${al.year} · ${list.length} 首 · ${fmtTotal(store.albumDuration(al))}</p>
          <p class="hero-meta">${esc(al.fmt)} · ${esc(al.quality)} · ${al.source === 'webdav' ? 'WebDAV 曲源' : '本地目录'}</p>
          <div class="hero-actions">
            <button class="btn btn-primary btn-lg" type="button" data-act="play-collection" data-collection="album:${al.id}">${icon('play')}<span>播放全部</span></button>
            <button class="btn btn-ghost btn-lg" type="button" data-act="shuffle-collection" data-collection="album:${al.id}">${icon('shuffle')}<span>随机播放</span></button>
          </div>
        </div>
      </div>
      <div class="tlist" data-collection="album:${al.id}">${list.map((t, i) => V.trackRow(t, { index: i, hideAlbum: true })).join('')}</div>
    </div>`;
  };

  /* ---------- 歌手详情 ---------- */
  V.artist = function (params) {
    const a = store.artist(params.id);
    if (!a) return notFound('这位歌手不存在');
    const tracks = store.artistTracks(a.id);
    const top = tracks.slice().sort((x, y) => (y.plays || 0) - (x.plays || 0)).slice(0, 5);
    const albums = store.artistAlbums(a.id);
    return `<div class="page">
      <div class="hero hero-artist">
        <div class="hero-art hero-avatar"><img class="avatar" src="${art.avatar(a)}" alt=""></div>
        <div class="hero-body">
          <div class="eyebrow">歌手</div>
          <h1 class="hero-title">${esc(a.name)}</h1>
          <p class="hero-meta">${esc(a.genre)} · ${albums.length} 张专辑 · ${tracks.length} 首</p>
          <div class="hero-actions">
            <button class="btn btn-primary btn-lg" type="button" data-act="play-collection" data-collection="artist:${a.id}">${icon('play')}<span>播放全部</span></button>
            <button class="btn btn-ghost btn-lg" type="button" data-act="shuffle-collection" data-collection="artist:${a.id}">${icon('shuffle')}<span>随机播放</span></button>
          </div>
        </div>
      </div>
      <section class="section"><div class="section-head"><h2>热门歌曲</h2></div>
        <div class="tlist" data-collection="artist:${a.id}">${top.map((t, i) => V.trackRow(t, { index: i, hideAlbum: false })).join('')}</div></section>
      <section class="section"><div class="section-head"><h2>专辑</h2></div>
        <div class="card-grid">${albums.map(V.albumCard).join('')}</div></section>
    </div>`;
  };

  /* ---------- 播放页 ---------- */
  V.nowPlaying = function (npLyricsOpen) {
    const p = player.state;
    const t = p.trackId ? store.track(p.trackId) : null;
    if (!t) return '';
    const al = album(t.albumId);
    const lines = parseLrc(D.lyrics[t.id] || '');
    const hasLyr = lines.length > 0;
    const timed = lines.some(l => l.time >= 0);
    const offset = store.state.offsets[t.id] || 0;
    const liked = store.isLiked(t.id);
    const busy = ['loading', 'connecting', 'reading', 'transcode'].indexOf(p.stage) >= 0;

    const lyrics = hasLyr ? `<div class="np-lyrics" data-timed="${timed ? 1 : 0}">
      <div class="lyr-head"><span>歌词${timed ? '' : ' · 纯文本'}</span>
        ${timed ? `<div class="lyr-tools"><button type="button" data-act="lyr-offset" data-delta="-0.5" aria-label="歌词提前半秒">−0.5s</button><button type="button" data-act="lyr-offset" data-delta="0.5" aria-label="歌词延后半秒">+0.5s</button></div>` : ''}
      </div>
      <div class="lyr-scroll" data-lyr-scroll tabindex="0">
        <div class="lyr-list" data-lyr-list>${lines.map(l => `<button class="lyr-line" type="button" data-act="lyr-seek"${l.time >= 0 ? ` data-time="${(l.time + offset).toFixed(2)}"` : ''}>${esc(l.text || '·')}</button>`).join('')}</div>
      </div>
      ${timed ? `<button class="lyr-back" type="button" data-act="lyr-follow" hidden>${icon('arrowLeft')}<span>回到当前行</span></button>` : ''}
    </div>` : '';

    const errBlock = p.stage === 'error' ? `<div class="np-error"><div class="np-error-msg">${esc(p.error.message)}</div><div class="np-error-hint">${esc(p.error.hint || '')}</div>
      <div class="np-error-actions"><button class="btn btn-primary btn-sm" type="button" data-act="np-retry">${icon('refresh')}<span>重试</span></button><button class="btn btn-ghost btn-sm" type="button" data-act="next">下一首</button></div></div>` : '';

    return `<div class="np-shell" data-np data-lyrics="${npLyricsOpen && hasLyr ? 1 : 0}">
      <header class="np-top">
        <button class="icon-btn" type="button" data-act="np-close" aria-label="收起播放页">${icon('collapse')}</button>
        <div class="np-top-mid"><span class="eyebrow" data-np-state>${busy ? '<span class="spin"></span>' + esc(p.stageText) : p.playing ? '正在播放' : '已暂停'}</span><span class="np-ctx">来自 ${esc(p.ctxLabel || al.title)}</span></div>
        <button class="icon-btn" type="button" data-act="np-more" aria-label="更多操作">${icon('more')}</button>
      </header>
      <div class="np-body${hasLyr ? ' has-lyrics' : ''}">
        <div class="np-art"><img class="np-cover" src="${art.cover(al)}" alt="${esc(al.title)} 封面"></div>
        <div class="np-info">
          <div class="np-titles"><h1 class="np-title">${esc(t.title)}</h1><p class="np-sub">${esc(t.artist)} · ${esc(al.title)} · ${esc(t.format)}</p>${!hasLyr ? '<p class="np-nolyr">这首歌暂时没有歌词，可在“更多”里由管理员上传或编辑</p>' : ''}</div>
          ${p.stage === 'error' ? errBlock : V.progress(p.duration, p.position, 'np')}
          ${busy ? `<div class="np-stage">${esc(p.stageText)}${p.stageDetail ? ' · ' + esc(p.stageDetail) : ''}</div>` : ''}
          <div class="np-controls">
            <button class="icon-btn mode-btn" type="button" data-act="mode" aria-label="${player.MODE_LABEL[p.mode]}">${icon(player.MODE_ICON[p.mode])}</button>
            <button class="icon-btn big" type="button" data-act="prev" aria-label="上一首">${icon('prev')}</button>
            <button class="play-btn xl" type="button" data-act="toggle" aria-label="${p.playing ? '暂停' : '播放'}">${icon(p.playing ? 'pause' : 'play')}</button>
            <button class="icon-btn big" type="button" data-act="next" aria-label="下一首">${icon('next')}</button>
            ${V.likeBtn(t.id, 'big')}
          </div>
          <div class="np-foot">
            <button class="btn btn-ghost btn-sm np-lyr-toggle${npLyricsOpen ? ' is-on' : ''}" type="button" data-act="np-lyrics-toggle" ${hasLyr ? '' : 'disabled'}>词</button>
            <button class="btn btn-ghost btn-sm" type="button" data-act="np-queue">${icon('queue')}<span>队列</span></button>
            <button class="btn btn-ghost btn-sm" type="button" data-act="np-info">${icon('activity')}<span>播放信息</span></button>
          </div>
        </div>
        ${lyrics}
      </div>
    </div>`;
  };

  /* ---------- 设置 ---------- */
  V.settings = function () {
    const s = store.state, prefs = s.prefs;
    const usedGB = s.cache ? (s.cache.totalBytes / 1073741824).toFixed(2) : '0.00';
    const themeOpts = [['system', '跟随系统', 'monitor'], ['dark', '深色', 'moon'], ['light', '浅色', 'sun']];
    const qOpts = [['auto', '自动', '按编码与设备解码能力选择，浏览器不支持的格式按需转码'], ['original', '优先原音质', '不主动转码，遇到不支持格式会提示无法播放'], ['compatible', '优先兼容', '非 MP3 一律准备兼容副本，切换更快但占用转码缓存']];
    return `<div class="page page-settings">
      <div class="page-head"><div><h1 class="page-title">设置</h1><p class="page-sub">外观、播放、账号与数据</p></div></div>

      <section class="panel">
        <h2 class="panel-title">外观</h2>
        <div class="opt-grid" role="radiogroup" aria-label="主题">${themeOpts.map(o => `<button class="opt${prefs.theme === o[0] ? ' is-on' : ''}" type="button" role="radio" aria-checked="${prefs.theme === o[0]}" data-act="set-theme" data-value="${o[0]}">${icon(o[2])}<span>${o[1]}</span>${prefs.theme === o[0] ? `<em class="opt-check">${icon('check')}</em>` : ''}</button>`).join('')}</div>
        <p class="hint">深色用炭灰底与薄荷青，浅色用近白底与深青。系统开启“减少动态效果”时，界面动画会同步减弱。</p>
      </section>

      <section class="panel">
        <h2 class="panel-title">播放</h2>
        <div class="setting-row"><div><div class="setting-label">音质策略</div><div class="setting-hint">自动会结合编码、设备解码能力与曲源响应；手动可选优先原音质或优先兼容</div></div>
          <div class="seg" role="radiogroup" aria-label="音质策略">${qOpts.map(o => `<button class="seg-btn${prefs.quality === o[0] ? ' is-on' : ''}" type="button" role="radio" aria-checked="${prefs.quality === o[0]}" data-act="set-quality" data-value="${o[0]}" title="${esc(o[2])}">${o[1]}</button>`).join('')}</div>
        </div>
        <div class="setting-row"><div><div class="setting-label">移动网络预取下一首</div><div class="setting-hint">仅在当前曲目稳定播放后开始；手动点歌始终优先，失效任务立即让位</div></div>
          <button class="switch" type="button" role="switch" aria-checked="${prefs.prefetch}" aria-label="移动网络预取下一首" data-act="toggle-prefetch"><span class="switch-dot"></span></button>
        </div>
        <div class="setting-row"><div><div class="setting-label">缓存上限</div><div class="setting-hint">已用 ${usedGB} GB（转码缓存 ${s.cache ? (s.cache.transcodeBytes / 1048576).toFixed(0) : 0} MB · 封面 ${s.cache ? (s.cache.coverBytes / 1048576).toFixed(1) : 0} MB），共 ${prefs.cacheLimit} GB。清理缓存不会影响原文件、歌词修订、歌单和收藏</div></div>
          <div class="range-wrap"><input type="range" min="1" max="20" step="1" value="${prefs.cacheLimit}" data-act="cache-limit" aria-label="缓存上限（GB）"><output>${prefs.cacheLimit} GB</output></div>
        </div>
      </section>

      <section class="panel">
        <h2 class="panel-title">账号与设备</h2>
        <div class="account-card">
          <img class="account-avatar" src="assets/icons/yumusic.svg" alt="">
          <div class="account-main"><div class="setting-label">${esc(s.user.name || s.user.username)}</div><div class="setting-hint">${s.user.role === 'admin' ? '管理员' : s.user.role === 'guest' ? '访客（只读）' : '成员'} · ${esc(s.user.username)} · 私人曲库</div></div>
          <button class="btn btn-ghost btn-sm" type="button" data-act="change-password">${icon('lock')}<span>修改密码</span></button>
          <button class="btn btn-ghost btn-sm" type="button" data-act="logout">${icon('logout')}<span>退出登录</span></button>
        </div>
        <div class="device-list">${s.devices.map(d => `<div class="device">
            <span class="device-ico">${icon(d.kind === 'mobile' ? 'monitor' : 'monitor')}</span>
            <div class="device-main"><div class="setting-label">${esc(d.name)} ${d.current ? '<em class="tag">此设备</em>' : ''}</div>
              <div class="setting-hint">${d.current ? '正在使用' : '最近活动 ' + fmtRel(d.lastActive)}${d.saved && store.track(d.saved.trackId) ? ' · 停在 ' + fmtTime(d.saved.position) + ' · ' + esc(store.track(d.saved.trackId).title) : ''}</div></div>
            ${!d.current && d.saved ? `<button class="btn btn-ghost btn-sm" type="button" data-act="take-device" data-id="${d.id}">${icon('swap')}<span>在此设备接续</span></button>` : ''}
          </div>`).join('')}</div>
        <p class="hint">只有主动点击“接续”才会写入进度；旧设备迟到的上报不会覆盖新位置。</p>
      </section>

      <section class="panel">
        <h2 class="panel-title">后台与数据</h2>
        ${s.user.role === 'admin' ? `<div class="setting-row"><div><div class="setting-label">管理后台</div><div class="setting-hint">曲源、音乐、用户、播放诊断、存储、备份与系统设置</div></div><a class="btn btn-ghost btn-sm" href="admin.html">${icon('shield')}<span>打开后台</span></a></div>` : ''}
        <div class="setting-row"><div><div class="setting-label">刷新曲库</div><div class="setting-hint">重新从服务器读取歌曲、歌单与收藏（不改变播放进度）</div></div><button class="btn btn-ghost btn-sm" type="button" data-act="reload-data">${icon('refresh')}<span>刷新</span></button></div>
      </section>

      <section class="panel">
        <h2 class="panel-title">关于</h2>
        <div class="about"><img class="about-mark" src="assets/icons/yumusic-mark.svg" alt="宇见音乐">
          <div><div class="setting-label">宇见 · 音乐 ${esc(D.version || '3.0')}</div><div class="setting-hint">私人音乐库 · 真实流媒体播放 · 曲库与账号数据保存在服务器 SQLite</div></div></div>
      </section>
    </div>`;
  };

  /* ---------- 我的（手机） ---------- */
  V.me = function () {
    const s = store.state;
    const item = (href, ic, label, extra) => `<a class="me-item" href="${href}"><span class="me-ico">${icon(ic)}</span><span class="me-label">${label}</span>${extra ? `<em>${extra}</em>` : ''}${icon('chevronRight', 'me-arrow')}</a>`;
    return `<div class="page page-me">
      <div class="me-head"><img class="me-avatar" src="assets/icons/yumusic.svg" alt=""><div><div class="me-name">${esc(s.user.name)}</div><div class="me-sub">${s.user.role === 'admin' ? '管理员' : s.user.role === 'guest' ? '访客' : '成员'} · ${esc(s.user.username)}</div></div></div>
      <div class="me-group">
        ${item('#/likes', 'heartFill', '我喜欢', store.likedCount() + ' 首')}
        ${item('#/recent', 'clock', '最近播放', s.history.length + ' 首')}
      </div>
      <div class="me-group">
        <div class="me-group-title">我的歌单<button class="link link-btn" type="button" data-act="new-playlist">新建</button></div>
        ${s.playlists.map(p => `<a class="me-pl" href="#/playlist/${p.id}"><span class="me-pl-art">${p.trackIds[0] && store.track(p.trackIds[0]) ? V.cover(store.track(p.trackIds[0]).albumId) : ''}</span><span class="me-pl-main"><span class="me-label">${esc(p.name)}</span><em>${p.trackIds.length} 首</em></span>${icon('chevronRight', 'me-arrow')}</a>`).join('')}
      </div>
      <div class="me-group">
        ${item('#/settings', 'settings', '设置', '')}
        <a class="me-item" href="admin.html"><span class="me-ico">${icon('shield')}</span><span class="me-label">管理后台</span>${icon('chevronRight', 'me-arrow')}</a>
        <button class="me-item me-item-btn" type="button" data-act="logout"><span class="me-ico">${icon('logout')}</span><span class="me-label">退出登录</span></button>
      </div>
      <div class="me-foot">宇见 · 音乐 ${esc(D.version || '3.0')}</div>
    </div>`;
  };

  V.parseLrc = parseLrc;
  V.notFound = notFound;
})(YM.views);
