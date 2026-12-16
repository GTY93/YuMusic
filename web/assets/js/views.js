/* YuMusic 3.0 — 页面视图（首页 / 音乐库 / 搜索 / 我喜欢 / 最近播放 / 目录） */
window.YM = window.YM || {};

YM.views = (function () {
  const { esc, icon, fmtTime, fmtRel, fmtTotal } = YM.ui;
  const store = YM.store, player = YM.player, D = YM.data, art = YM.art;
  const V = {};

  const album = (id) => store.album(id);

  function cover(albumId, cls) {
    const al = typeof albumId === 'string' ? album(albumId) : albumId;
    if (!al) return '';
    return `<img class="cover${cls ? ' ' + cls : ''}" src="${art.cover(al)}" alt="" loading="lazy" draggable="false">`;
  }

  function likeBtn(id, cls) {
    const on = store.isLiked(id);
    return `<button class="icon-btn like${on ? ' on' : ''}${cls ? ' ' + cls : ''}" type="button" data-act="like" data-id="${id}" aria-pressed="${on}" aria-label="${on ? '取消喜欢' : '喜欢'}">${icon(on ? 'heartFill' : 'heart')}</button>`;
  }

  function eq() { return '<span class="eq" aria-hidden="true"><i></i><i></i><i></i></span>'; }

  function isCur(t) { return player.state.trackId === t.id; }
  function isPlaying(t) { return isCur(t) && player.state.playing; }

  function trackRow(t, o) {
    o = o || {};
    const cur = isCur(t), playing = isPlaying(t);
    const busy = cur && ['loading', 'connecting', 'reading', 'transcode'].indexOf(player.state.stage) >= 0;
    const num = o.index != null ? (playing ? eq() : busy ? '<span class="spin"></span>' : `<span class="trow-num">${o.index + 1}</span>`) : '';
    return `<div class="trow${cur ? ' is-current' : ''}${playing ? ' is-playing' : ''}${o.drag ? ' can-drag' : ''}${o.drag ? '' : ' no-grip'}" data-track="${t.id}" data-act="play-row"${o.playlist ? ` data-playlist="${o.playlist}"` : ''}${o.history ? ' data-history="1"' : ''}${o.drag ? ' draggable="true"' : ''}>
      <div class="trow-grip" data-grip aria-hidden="true">${o.drag ? icon('grip') : ''}</div>
      <div class="trow-idx">${num}<button class="trow-play" type="button" data-act="play-row" aria-label="${playing ? '暂停' : '播放'} ${esc(t.title)}">${icon(playing ? 'pause' : 'play')}</button></div>
      ${o.hideCover ? '<span class="trow-cover-gap"></span>' : cover(t.albumId, 'trow-cover')}
      <div class="trow-main"><div class="trow-title">${esc(t.title)}</div><div class="trow-sub">${esc(t.artist)}${o.hideAlbum ? '' : ' · ' + esc(t.album)}</div></div>
      <div class="trow-album">${o.hideAlbum ? '' : `<a class="trow-album-link" href="#/album/${t.albumId}">${esc(t.album)}</a>`}</div>
      <div class="trow-fmt">${esc(t.format)}</div>
      <div class="trow-dur">${fmtTime(t.duration)}</div>
      ${likeBtn(t.id)}
      <button class="icon-btn trow-more" type="button" data-act="track-menu" aria-label="更多操作">${icon('more')}</button>
    </div>`;
  }

  function miniRow(t, at) {
    const cur = isCur(t);
    return `<div class="mini${cur ? ' is-current' : ''}" data-track="${t.id}" data-act="play-row" data-collection="recent"${at ? ' data-history="1"' : ''}>
      ${cover(t.albumId, 'mini-cover')}
      <div class="mini-main"><div class="mini-title">${esc(t.title)}</div><div class="mini-sub">${esc(t.artist)}${at ? ' · ' + esc(fmtRel(at)) : ''}</div></div>
      ${likeBtn(t.id)}
      <button class="icon-btn" type="button" data-act="track-menu" aria-label="更多操作">${icon('more')}</button>
    </div>`;
  }

  function progress(duration, position, scope) {
    const pct = duration ? Math.min(100, (position / duration) * 100) : 0;
    return `<div class="prog" data-scope="${scope}">
      <span class="prog-time" data-elapsed>${fmtTime(position)}</span>
      <div class="prog-bar" data-seek role="slider" tabindex="0" aria-label="播放进度" aria-valuemin="0" aria-valuemax="${Math.round(duration)}" aria-valuenow="${Math.round(position)}"><div class="prog-fill" data-fill style="width:${pct}%"><span class="prog-knob"></span></div></div>
      <span class="prog-time" data-duration>${fmtTime(duration)}</span>
    </div>`;
  }

  function plCover(pl) {
    const albums = store.playlistCoverAlbums(pl);
    if (albums.length === 1) return `<div class="plcover">${cover(albums[0])}</div>`;
    if (albums.length > 1) {
      const four = albums.slice(0, 4);
      while (four.length < 4) four.push(albums[0]);
      return `<div class="plcover mosaic">${four.map(a => cover(a)).join('')}</div>`;
    }
    return `<div class="plcover empty">${icon('library')}</div>`;
  }

  function albumCard(al) {
    return `<a class="card" href="#/album/${al.id}">
      <div class="card-art">${cover(al)}<button class="card-play" type="button" data-act="play-collection" data-collection="album:${al.id}" aria-label="播放 ${esc(al.title)}">${icon('play')}</button></div>
      <div class="card-title">${esc(al.title)}</div>
      <div class="card-sub">${esc(al.artist)} · ${al.year}</div>
    </a>`;
  }

  function plCard(pl) {
    return `<a class="card" href="#/playlist/${pl.id}">
      <div class="card-art">${plCover(pl)}<button class="card-play" type="button" data-act="play-collection" data-collection="playlist:${pl.id}" aria-label="播放 ${esc(pl.name)}">${icon('play')}</button></div>
      <div class="card-title">${esc(pl.name)}</div>
      <div class="card-sub">${pl.trackIds.length} 首 · ${fmtTotal(store.playlistDuration(pl))}</div>
    </a>`;
  }

  function emptyLibrary() {
    const admin = store.state.user.role === 'admin';
    return `<div class="empty">
      <img class="empty-mark" src="assets/icons/yumusic-mark.svg" alt="">
      <h2>${admin ? '连接音乐目录' : '曲库还没有歌曲'}</h2>
      <p>${admin ? '添加本地目录或 WebDAV 目录，先测试连接、预览曲目数量，再开始扫描。' : '管理员还没有为这个账号开放曲库，稍后再来看看。'}</p>
      ${admin ? `<a class="btn btn-primary btn-lg" href="admin.html#sources">${icon('folder')}<span>前往后台连接目录</span></a>` : ''}
    </div>`;
  }

  /* ---------- 首页 ---------- */
  function banner() {
    const p = player.state;
    let t = p.trackId ? store.track(p.trackId) : null;
    let isCur = !!t;
    if (!t) {
      const al = D.albums.slice().sort((a, b) => b.added.localeCompare(a.added))[0];
      if (!al) return '';
      t = store.track(al.trackIds[0]);
    }
    const al = album(t.albumId);
    const hero = art.hero(al);
    const busy = isCur && ['loading', 'connecting', 'reading', 'transcode'].indexOf(p.stage) >= 0;
    let eyebrow, label, act, meta, err = false;
    if (!isCur) {
      eyebrow = '最近入库'; label = '播放专辑'; act = 'banner-play'; meta = `${al.artist} · ${al.year} · ${al.trackIds.length} 首`;
    } else if (p.stage === 'error') {
      err = true; eyebrow = '无法播放'; label = '重试'; act = 'banner-retry'; meta = p.error.message + (p.error.hint ? ' · ' + p.error.hint : '');
    } else if (p.playing) {
      eyebrow = '正在播放'; label = '暂停'; act = 'banner-toggle'; meta = `${t.artist} · ${al.title}`;
    } else if (busy) {
      eyebrow = p.stageText + (p.stageDetail ? ' · ' + p.stageDetail : ''); label = '正在准备'; act = ''; meta = `${t.artist} · ${al.title}`;
    } else {
      eyebrow = p.position > 1 ? '上次听到 ' + fmtTime(p.position) : '已暂停'; label = '继续播放'; act = 'banner-toggle'; meta = `${t.artist} · ${al.title}`;
    }
    return `<section class="banner${err ? ' is-error' : ''}">
      <div class="banner-bg"><img class="bg-wide" src="${hero.wide}" alt=""><img class="bg-sq" src="${hero.square}" alt=""></div>
      <div class="banner-shade"></div>
      <div class="banner-body">
        <div class="eyebrow">${busy ? '<span class="spin"></span>' : ''}${esc(eyebrow)}</div>
        <h2 class="banner-title">${esc(t.title)}</h2>
        <p class="banner-meta">${esc(meta)}</p>
        <div class="banner-actions">
          <button class="btn btn-primary btn-lg" type="button" data-act="${act}" ${!act ? 'disabled' : ''}>${icon(act === 'banner-retry' ? 'refresh' : act === 'banner-toggle' && p.playing ? 'pause' : 'play')}<span>${esc(label)}</span></button>
          ${likeBtn(t.id, 'btn-like')}
          ${err ? `<button class="btn btn-ghost btn-lg" type="button" data-act="next">下一首</button>` : ''}
        </div>
        ${isCur && !err ? progress(p.duration, p.position, 'banner') : ''}
      </div>
    </section>`;
  }

  V.home = function () {
    if (!D.tracks.length) return emptyLibrary();
    const s = store.state;
    const pls = s.playlists.slice().sort((a, b) => plPlays(b) - plPlays(a)).slice(0, 6);
    const hist = s.history.slice(0, 6);
    const byAdded = D.tracks.slice().sort((a, b) => String(b.added).localeCompare(String(a.added)) || (Number(b.id) - Number(a.id)));
    const added = byAdded.slice(0, 6);
    const liked = store.likedTracks().slice(0, 6);
    const albums = D.albums.slice().sort((a, b) => String(b.added).localeCompare(String(a.added))).slice(0, 8);
    const artists = D.artists.slice(0, 8);
    const rec = recommend();
    const trackSection = (title, list, link) => list.length ? `<section class="section">
      <div class="section-head"><h2>${title}</h2>${link ? `<a class="link" href="${link}">查看全部</a>` : ''}</div>
      <div class="recent-grid">${list.map(t => miniRow(t)).join('')}</div>
    </section>` : '';
    const plSection = pls.length ? `<section class="section">
      <div class="section-head"><h2>我的歌单</h2><a class="link" href="#/library?tab=playlists">查看全部</a></div>
      <div class="rail rail-pl">${pls.map(plCard).join('')}</div>
    </section>` : '';
    const albumSection = albums.length ? `<section class="section">
      <div class="section-head"><h2>专辑</h2><a class="link" href="#/library?tab=albums">查看全部</a></div>
      <div class="card-grid">${albums.map(albumCard).join('')}</div>
    </section>` : '';
    const artistSection = artists.length ? `<section class="section">
      <div class="section-head"><h2>歌手</h2><a class="link" href="#/library?tab=artists">查看全部</a></div>
      <div class="card-grid artist-grid">${artists.map(a => `<a class="acard" href="#/artist/${a.id}"><img class="avatar" src="${art.avatar(a)}" alt=""><div class="acard-name">${esc(a.name)}</div><div class="acard-sub">${store.artistAlbums(a.id).length} 张专辑 · ${store.artistTracks(a.id).length} 首</div></a>`).join('')}</div>
    </section>` : '';
    return `<div class="page page-home">${banner()}${trackSection('最近播放', hist.map(h => store.track(h.trackId)).filter(Boolean), '#/recent')}${trackSection('最近添加', added, '#/library?tab=songs&sort=recent')}${trackSection('我的收藏', liked, '#/likes')}${trackSection('随机推荐', rec, '')}${plSection}${albumSection}${artistSection}</div>`;
  };

  let recCache = null;
  function recommend() {
    if (!D.tracks.length) return [];
    const sig = D.tracks.length + ':' + D.tracks[0].id + ':' + D.tracks[D.tracks.length - 1].id;
    if (recCache && recCache.sig === sig) return recCache.list;
    const pool = D.tracks.slice();
    for (let i = pool.length - 1; i > 0; i--) { const j = Math.floor(Math.random() * (i + 1)); [pool[i], pool[j]] = [pool[j], pool[i]]; }
    recCache = { sig, list: pool.slice(0, 6) };
    return recCache.list;
  }
  V.recommend = recommend;

  function plPlays(pl) { return store.playlistTracks(pl).reduce((n, t) => n + (t.plays || 0), 0); }

  /* ---------- 音乐库 ---------- */
  V.library = function (params) {
    if (!D.tracks.length) return emptyLibrary();
    const s = store.state;
    const tab = ['songs', 'albums', 'artists', 'playlists'].indexOf(params.tab) >= 0 ? params.tab : 'songs';
    const sort = ['recent', 'title', 'album'].indexOf(params.sort) >= 0 ? params.sort : 'recent';
    const tabs = [['songs', '歌曲', D.tracks.length], ['albums', '专辑', D.albums.length], ['artists', '歌手', D.artists.length], ['playlists', '歌单', s.playlists.length]];
    let body = '';

    if (tab === 'songs') {
      const fGenre = params.genre || '', fYear = params.year || '', fSource = params.source || '';
      let pool = D.tracks;
      if (fGenre) pool = pool.filter(t => t.genre === fGenre);
      if (fYear) pool = pool.filter(t => String(t.year) === fYear);
      if (fSource) pool = pool.filter(t => t.sourceId === fSource);
      const list = store.sortTracks(pool, sort);
      const limit = (YM.app && YM.app.songsLimit) || 80;
      const shown = list.slice(0, limit);
      const genres = Array.from(new Set(D.tracks.map(t => t.genre).filter(Boolean))).sort((a, b) => a.localeCompare(b, 'zh-Hans-CN'));
      const years = Array.from(new Set(D.tracks.map(t => t.year).filter(y => y > 0))).sort((a, b) => b - a);
      const sources = [];
      const seenSrc = {};
      D.tracks.forEach(t => { if (t.sourceId && !seenSrc[t.sourceId]) { seenSrc[t.sourceId] = 1; sources.push({ id: t.sourceId, name: t.sourceName }); } });
      const qs = (extra) => { const p = new URLSearchParams(); p.set('tab', 'songs'); p.set('sort', sort); if (fGenre) p.set('genre', fGenre); if (fYear) p.set('year', fYear); if (fSource) p.set('source', fSource); Object.keys(extra || {}).forEach(k => { if (extra[k]) p.set(k, extra[k]); else p.delete(k); }); return '#/library?' + p.toString(); };
      body = `<div class="list-tools"><span class="list-count">${list.length} 首歌曲${(fGenre || fYear || fSource) ? `（全部 ${D.tracks.length} 首）` : ''}</span>
          <div class="list-filters">
            ${genres.length > 1 ? `<label class="select"><span>流派</span><select data-act="filter-select" data-key="genre" aria-label="按流派筛选"><option value="">全部</option>${genres.map(g => `<option value="${esc(g)}"${fGenre === g ? ' selected' : ''}>${esc(g)}</option>`).join('')}</select></label>` : ''}
            ${years.length > 1 ? `<label class="select"><span>年份</span><select data-act="filter-select" data-key="year" aria-label="按年份筛选"><option value="">全部</option>${years.map(y => `<option value="${y}"${fYear === String(y) ? ' selected' : ''}>${y}</option>`).join('')}</select></label>` : ''}
            ${sources.length > 1 ? `<label class="select"><span>来源</span><select data-act="filter-select" data-key="source" aria-label="按来源筛选"><option value="">全部</option>${sources.map(s => `<option value="${esc(s.id)}"${fSource === s.id ? ' selected' : ''}>${esc(s.name)}</option>`).join('')}</select></label>` : ''}
            ${(fGenre || fYear || fSource) ? `<a class="link" href="${qs({ genre: '', year: '', source: '' })}">清除筛选</a>` : ''}
            <label class="select"><span>排序</span><select data-act="sort-select" aria-label="排序方式">
              <option value="recent"${sort === 'recent' ? ' selected' : ''}>最近添加</option>
              <option value="title"${sort === 'title' ? ' selected' : ''}>名称</option>
              <option value="album"${sort === 'album' ? ' selected' : ''}>专辑曲序</option>
            </select></label>
          </div></div>
        ${list.length ? `<div class="tlist" data-collection="songs:${sort}">${shown.map((t, i) => trackRow(t, { index: i })).join('')}</div>` : `<div class="empty empty-sm"><h2>没有符合条件的歌曲</h2><p>换一个筛选条件，或回到全部歌曲。</p><a class="btn btn-primary" href="${qs({ genre: '', year: '', source: '' })}">查看全部歌曲</a></div>`}
        ${list.length > shown.length ? `<div class="load-more-wrap"><button class="btn btn-ghost" type="button" data-act="load-more">加载更多（已显示 ${shown.length} / ${list.length}）</button></div>` : ''}`;
    } else if (tab === 'albums') {
      const list = D.albums.slice().sort((a, b) => sort === 'title' ? a.title.localeCompare(b.title, 'zh-Hans-CN') : b.added.localeCompare(a.added));
      body = `<div class="list-tools"><span class="list-count">${list.length} 张专辑</span>
          <label class="select"><span>排序</span><select data-act="sort-select" aria-label="排序方式">
            <option value="recent"${sort === 'recent' ? ' selected' : ''}>最近添加</option>
            <option value="title"${sort === 'title' ? ' selected' : ''}>名称</option>
          </select></label></div>
        <div class="card-grid">${list.map(albumCard).join('')}</div>`;
    } else if (tab === 'artists') {
      body = `<div class="card-grid artist-grid">${D.artists.map(a => {
        const n = store.artistTracks(a.id).length;
        return `<a class="acard" href="#/artist/${a.id}"><img class="avatar" src="${art.avatar(a)}" alt=""><div class="acard-name">${esc(a.name)}</div><div class="acard-sub">${store.artistAlbums(a.id).length} 张专辑 · ${n} 首</div></a>`;
      }).join('')}</div>`;
    } else {
      body = `<div class="list-tools"><span class="list-count">${s.playlists.length} 个歌单</span>
          <button class="btn btn-primary btn-sm" type="button" data-act="new-playlist">${icon('plus')}<span>新建歌单</span></button></div>
        <div class="card-grid">${s.playlists.map(plCard).join('')}
          <button class="card card-new" type="button" data-act="new-playlist"><span class="card-new-plus">${icon('plus')}</span><span class="card-title">新建歌单</span><span class="card-sub">把喜欢的歌放在一起</span></button>
        </div>`;
    }

    return `<div class="page">
      <div class="page-head lib-head">
        <div><h1 class="page-title">音乐库</h1><p class="page-sub">${D.tracks.length} 首歌曲 · ${D.albums.length} 张专辑 · ${D.artists.length} 位歌手</p></div>
        <div class="page-actions">
          <a class="btn btn-ghost lib-folder" href="#/folders?path=${encodeURIComponent('/音乐')}">${icon('folder')}<span>目录浏览</span></a>
          <button class="btn btn-ghost lib-more" type="button" data-act="library-menu" aria-label="浏览与排序">${icon('more')}<span>更多</span></button>
        </div>
      </div>
      <div class="tabs" role="tablist">${tabs.map(t => `<a class="tab${t[0] === tab ? ' is-on' : ''}" role="tab" aria-selected="${t[0] === tab}" href="#/library?tab=${t[0]}${t[0] === 'songs' || t[0] === 'albums' ? '&sort=' + sort : ''}">${t[1]}<em>${t[2]}</em></a>`).join('')}</div>
      ${body}
    </div>`;
  };

  /* ---------- 搜索 ---------- */
  V.search = function (params) {
    const q = (params.q || '').trim();
    if (!q) {
      const recent = (YM.app && YM.app.recentSearches) || [];
      return `<div class="page page-search">
        ${recent.length ? `<section class="section"><div class="section-head"><h2>最近搜索</h2><button class="link link-btn" type="button" data-act="clear-searches">清除</button></div>
          <div class="chips">${recent.map(r => `<a class="chip" href="#/search?q=${encodeURIComponent(r)}">${icon('clock')}<span>${esc(r)}</span></a>`).join('')}</div></section>` : ''}
        <section class="section"><div class="section-head"><h2>搜索曲库</h2></div>
          <p class="hint">输入歌曲名、歌手、专辑或歌单名称，支持中文与英文，多个关键词用空格分隔。</p></section>
      </div>`;
    }
    const res = store.search(q);
    if (!res.total) {
      return `<div class="page page-search">
        <div class="empty empty-sm"><h2>没有找到“${esc(q)}”</h2><p>换一个关键词，或检查拼写。搜索会同时匹配歌曲、歌手、专辑、歌单和文件夹。</p></div></div>`;
    }
    const sec = (title, inner, count) => `<section class="section"><div class="section-head"><h2>${title}</h2><span class="section-count">${count}</span></div>${inner}</section>`;
    let html = `<div class="page page-search"><div class="search-summary">找到 ${res.total} 项与“${esc(q)}”相关的结果</div>`;
    if (res.tracks.length) html += sec('歌曲', `<div class="tlist" data-collection="search">${res.tracks.map((t, i) => trackRow(t, { index: i })).join('')}</div>`, res.tracks.length + ' 首');
    if (res.albums.length) html += sec('专辑', `<div class="card-grid">${res.albums.map(albumCard).join('')}</div>`, res.albums.length + ' 张');
    if (res.artists.length) html += sec('歌手', `<div class="card-grid artist-grid">${res.artists.map(a => `<a class="acard" href="#/artist/${a.id}"><img class="avatar" src="${art.avatar(a)}" alt=""><div class="acard-name">${esc(a.name)}</div><div class="acard-sub">${esc(a.genre)}</div></a>`).join('')}</div>`, res.artists.length + ' 位');
    if (res.playlists.length) html += sec('歌单', `<div class="card-grid">${res.playlists.map(plCard).join('')}</div>`, res.playlists.length + ' 个');
    if (res.folders.length) html += sec('文件夹', `<div class="folder-list">${res.folders.map(f => `<a class="folder-row" href="#/folders?path=${encodeURIComponent(f.path)}">${icon('folder')}<span>${esc(f.name)}</span></a>`).join('')}</div>`, res.folders.length + ' 个');
    return html + '</div>';
  };

  /* ---------- 我喜欢 ---------- */
  V.likes = function () {
    const list = store.likedTracks();
    const head = `<div class="hero">
        <div class="hero-art likes-art">${icon('heartFill')}</div>
        <div class="hero-body">
          <div class="eyebrow">收藏</div>
          <h1 class="hero-title">我喜欢</h1>
          <p class="hero-sub">${list.length} 首歌曲${list.length ? ' · ' + fmtTotal(store.totalDuration(list)) : ''}</p>
          ${list.length ? `<div class="hero-actions">
            <button class="btn btn-primary btn-lg" type="button" data-act="play-collection" data-collection="likes">${icon('play')}<span>播放全部</span></button>
            <button class="btn btn-ghost btn-lg" type="button" data-act="shuffle-collection" data-collection="likes">${icon('shuffle')}<span>随机播放</span></button>
          </div>` : ''}
        </div>
      </div>`;
    if (!list.length) {
      return `<div class="page">${head}<div class="empty empty-sm"><h2>还没有喜欢的歌曲</h2><p>在播放条或列表里点一下心形，歌曲会收进这里。</p><a class="btn btn-primary" href="#/library">去音乐库看看</a></div></div>`;
    }
    return `<div class="page">${head}<div class="tlist" data-collection="likes">${list.map((t, i) => trackRow(t, { index: i })).join('')}</div></div>`;
  };

  /* ---------- 最近播放 ---------- */
  V.recent = function () {
    const hist = store.state.history;
    const head = `<div class="page-head">
        <div><h1 class="page-title">最近播放</h1><p class="page-sub">${hist.length ? hist.length + ' 首 · 按真实播放记录排列' : '还没有播放记录'}</p></div>
        ${hist.length ? `<div class="page-actions"><button class="btn btn-ghost" type="button" data-act="clear-history">${icon('trash')}<span>清空历史</span></button></div>` : ''}
      </div>`;
    if (!hist.length) return `<div class="page">${head}<div class="empty empty-sm"><h2>这里还很安静</h2><p>播放过的歌曲会出现在这里，只保存在你的账号下。</p><a class="btn btn-primary" href="#/home">回到现在听</a></div></div>`;
    return `<div class="page">${head}<div class="tlist" data-collection="recent">${hist.map((h, i) => {
      const t = store.track(h.trackId);
      return t ? trackRow(t, { index: i, history: true }) : '';
    }).join('')}</div></div>`;
  };

  /* ---------- 目录浏览 ---------- */
  V.folders = function (params) {
    const path = params.path || '/音乐';
    const node = store.findFolder(path);
    if (!node) return `<div class="page"><div class="empty empty-sm"><h2>目录不存在</h2><p>这个目录可能已经离线或被移除。</p><a class="btn btn-primary" href="#/folders?path=${encodeURIComponent('/音乐')}">回到音乐目录</a></div></div>`;
    const parts = path.split('/').filter(Boolean);
    const crumbs = parts.map((seg, i) => {
      const p = '/' + parts.slice(0, i + 1).join('/');
      return i === parts.length - 1 ? `<span class="crumb is-current">${esc(seg)}</span>` : `<a class="crumb" href="#/folders?path=${encodeURIComponent(p)}">${esc(seg)}</a><span class="crumb-sep">/</span>`;
    }).join('');
    const dirs = node.children.length ? `<div class="folder-list">${node.children.map(c => `<a class="folder-row" href="#/folders?path=${encodeURIComponent(c.path)}">${icon('folder')}<span class="folder-name">${esc(c.name)}</span><em>${c.count} 首</em>${icon('chevronRight')}</a>`).join('')}</div>` : '';
    const files = node.trackIds.length ? `<div class="tlist" data-collection="folder:${encodeURIComponent(path)}">${node.trackIds.map((id, i) => trackRow(store.track(id), { index: i, hideAlbum: true })).join('')}</div>` : '';
    return `<div class="page">
      <div class="page-head"><div><h1 class="page-title">目录浏览</h1><nav class="crumbs" aria-label="路径">${crumbs}</nav></div>
      <div class="page-actions"><span class="page-sub">${node.count} 首歌曲</span></div></div>
      ${dirs}${files}
      ${!dirs && !files ? '<div class="empty empty-sm"><h2>空目录</h2><p>这个目录下没有可播放的音频文件。</p></div>' : ''}
    </div>`;
  };

  V.emptyLibrary = emptyLibrary;
  Object.assign(V, { cover, likeBtn, trackRow, miniRow, progress, plCover, albumCard, plCard, isCur, isPlaying, eq });
  return V;
})();
