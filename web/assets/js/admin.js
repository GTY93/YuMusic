/* YuMusic 3.0 — 管理后台：概览 / 曲源 / 音乐 / 用户 / 播放诊断 / 存储 / 备份 / 设置 / 日志
 * 全部页面均调用真实后端 API（/api/admin/*），无任何演示数据或模拟操作。 */
window.YM = window.YM || {};

YM.admin = (function () {
  const ui = YM.ui;
  const { esc, icon, toast, modal, confirm, fmtRel, fmtDay } = ui;
  const api = YM.api;

  let me = null;
  let site = { siteName: '宇见 · 音乐', siteDescription: '' };
  let version = '';
  let current = 'overview';
  let seq = 0;
  let pollTimer = null;
  let drawerOpen = false;
  let loggingIn = false;

  const view = () => document.getElementById('adm-view');

  /* ================= 通用工具 ================= */

  function fmtBytes(n) {
    n = Number(n) || 0;
    if (n < 1024) return n + ' B';
    const units = ['KB', 'MB', 'GB', 'TB'];
    let v = n / 1024, i = 0;
    while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
    return (v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2)) + ' ' + units[i];
  }

  function fmtUptime(sec) {
    sec = Math.max(0, Math.floor(Number(sec) || 0));
    const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
    if (d > 0) return d + ' 天 ' + h + ' 小时';
    if (h > 0) return h + ' 小时 ' + m + ' 分钟';
    return m + ' 分钟';
  }

  function fmtDateTime(ms) {
    if (!ms) return '—';
    const d = new Date(ms);
    const p = (n) => String(n).padStart(2, '0');
    return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes()) + ':' + p(d.getSeconds());
  }

  function fmtDuration(sec) {
    sec = Math.max(0, Math.floor(Number(sec) || 0));
    const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
    return h > 0 ? h + ':' + String(m).padStart(2, '0') + ':' + String(s).padStart(2, '0') : m + ':' + String(s).padStart(2, '0');
  }

  function clearTimers() {
    if (pollTimer) { clearTimeout(pollTimer); pollTimer = null; }
  }

  function poll(fn, ms) {
    clearTimers();
    pollTimer = setTimeout(async () => {
      pollTimer = null;
      try { await fn(); } catch (e) { /* 下一轮再试 */ }
    }, ms);
  }

  function errorPanel(err) {
    const msg = (err && err.message) || '请求失败';
    return `<div class="panel"><div class="empty empty-sm">
      <img class="empty-mark" src="assets/icons/yumusic-mark.svg" alt="">
      <h2>无法加载数据</h2>
      <p>${esc(msg)}</p>
      <button class="btn btn-primary btn-sm" type="button" data-act="retry">重试</button>
    </div></div>`;
  }

  function badge(text, kind) {
    return `<span class="badge badge-${kind || 'mute'}">${esc(text)}</span>`;
  }

  function levelBadge(level) {
    const l = String(level || '').toLowerCase();
    if (l === 'error') return badge('错误', 'bad');
    if (l === 'warn' || l === 'warning') return badge('警告', 'warn');
    return badge('信息', 'mute');
  }

  function sourceStatusBadge(src) {
    if (src.scanning) return `<span class="badge badge-warn"><span class="spin"></span>扫描中</span>`;
    if (!src.enabled) return badge('已停用', 'mute');
    if (src.status === 'ok') return badge('正常', 'ok');
    if (src.status === 'error') return badge('异常', 'bad');
    return badge('未测试', 'mute');
  }

  function roleBadge(role) {
    if (role === 'admin') return badge('管理员', 'ok');
    if (role === 'guest') return badge('访客', 'warn');
    return badge('成员', 'mute');
  }

  function parseHash() {
    const raw = (location.hash || '#/overview').replace(/^#\/?/, '');
    const [p, q] = raw.split('?');
    const params = {};
    new URLSearchParams(q || '').forEach((v, k) => { params[k] = v; });
    const segs = p.split('/').filter(Boolean).map((s) => { try { return decodeURIComponent(s); } catch (e) { return s; } });
    return { name: segs[0] || 'overview', segs, params };
  }

  function go(hash) { if (location.hash === hash) render(); else location.hash = hash; }

  function copyText(text) {
    const done = () => toast('已复制到剪贴板');
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(done).catch(() => fallback());
    } else fallback();
    function fallback() {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      try { document.execCommand('copy'); done(); } catch (e) { toast('复制失败，请手动选择文本', { kind: 'warn' }); }
      ta.remove();
    }
  }

  function bindClick(root, selector, handler) {
    root.querySelectorAll(selector).forEach((el) => {
      el.addEventListener('click', (e) => {
        e.preventDefault();
        handler(el, e);
      });
    });
  }

  /* ================= 抽屉 ================= */

  function openDrawer(opts) {
    const el = document.getElementById('adm-drawer');
    el.innerHTML = `<div class="adm-drawer-head">
        <h2>${esc(opts.title || '')}</h2>
        <button class="icon-btn" type="button" data-drawer-close aria-label="关闭">${icon('x')}</button>
      </div>
      <div class="adm-drawer-body">${opts.body || ''}</div>
      ${opts.foot ? `<div class="adm-drawer-foot">${opts.foot}</div>` : ''}`;
    el.hidden = false;
    drawerOpen = true;
    el.querySelector('[data-drawer-close]').addEventListener('click', closeDrawer);
    if (opts.onMount) opts.onMount(el);
  }

  function closeDrawer() {
    const el = document.getElementById('adm-drawer');
    if (!el) return;
    el.hidden = true;
    el.innerHTML = '';
    drawerOpen = false;
  }

  /* ================= 登录与权限 ================= */

  function showLogin() {
    if (document.getElementById('adm-login')) return;
    const el = document.createElement('div');
    el.id = 'adm-login';
    el.className = 'login-wrap';
    el.innerHTML = `<form class="login-card" id="adm-login-form" novalidate>
        <img class="login-mark" src="assets/icons/yumusic-mark.svg" alt="">
        <h1 class="login-title">管理后台</h1>
        <p class="login-sub">${esc(site.siteName || '宇见 · 音乐')} · 仅管理员可访问</p>
        <label class="field"><span class="field-label">管理员账号</span><input id="adm-login-user" type="text" autocomplete="username" autocapitalize="off" spellcheck="false" placeholder="管理员用户名" autofocus></label>
        <label class="field"><span class="field-label">密码</span><input id="adm-login-pass" type="password" autocomplete="current-password" placeholder="登录密码"></label>
        <div class="login-err" id="adm-login-err" hidden></div>
        <button class="btn btn-primary btn-lg login-btn" type="submit" id="adm-login-submit">登录</button>
        <p class="login-note"><a class="link" href="index.html">← 返回听歌</a></p>
      </form>`;
    document.body.appendChild(el);
    const form = el.querySelector('#adm-login-form');
    const errEl = el.querySelector('#adm-login-err');
    const btn = el.querySelector('#adm-login-submit');
    const showErr = (msg) => { errEl.textContent = msg; errEl.hidden = !msg; };
    form.addEventListener('submit', (e) => {
      e.preventDefault();
      const username = el.querySelector('#adm-login-user').value.trim();
      const password = el.querySelector('#adm-login-pass').value;
      if (!username || !password) { showErr('请输入用户名和密码'); return; }
      loggingIn = true;
      btn.disabled = true; btn.textContent = '正在登录…'; showErr('');
      api.post('/api/auth/login', { username, password })
        .then(() => location.reload())
        .catch((err) => {
          loggingIn = false;
          btn.disabled = false; btn.textContent = '登录';
          showErr((err && err.message) || '登录失败');
        });
    });
  }

  function showDenied() {
    const shell = document.querySelector('.adm-shell');
    if (shell) shell.style.display = 'none';
    if (document.getElementById('adm-denied')) return;
    const el = document.createElement('div');
    el.id = 'adm-denied';
    el.className = 'login-wrap';
    const who = me ? (me.name || me.username) : '';
    const role = me ? (me.role === 'guest' ? '访客' : '普通成员') : '';
    el.innerHTML = `<div class="login-card">
        <img class="login-mark" src="assets/icons/yumusic-mark.svg" alt="">
        <h1 class="login-title">需要管理员权限</h1>
        <p class="login-sub">当前账号${who ? '：' + esc(who) + '（' + esc(role) + '）' : ''}无权访问管理后台。</p>
        <a class="btn btn-primary btn-lg login-btn" href="index.html">返回听歌</a>
        <button class="btn btn-ghost btn-lg login-btn" type="button" id="adm-switch">切换账号</button>
      </div>`;
    document.body.appendChild(el);
    el.querySelector('#adm-switch').addEventListener('click', () => {
      api.post('/api/auth/logout').catch(() => { }).finally(() => location.reload());
    });
  }

  /* ================= 路由 ================= */

  const ROUTES = {
    overview: { title: '概览', render: renderOverview },
    sources: { title: '曲源', render: renderSources },
    tracks: { title: '音乐', render: renderTracks },
    users: { title: '用户', render: renderUsers },
    diagnostics: { title: '播放诊断', render: renderDiagnostics },
    storage: { title: '存储', render: renderStorage },
    backup: { title: '备份', render: renderBackup },
    settings: { title: '设置', render: renderSettings },
    logs: { title: '日志', render: renderLogs }
  };

  async function render(opts) {
    const r = parseHash();
    const name = ROUTES[r.name] ? r.name : 'overview';
    current = name;
    clearTimers();
    if (!(opts && opts.keepDrawer)) closeDrawer();
    document.querySelectorAll('.adm-link').forEach((a) => a.classList.toggle('is-on', a.dataset.nav === name));
    document.getElementById('adm-title').textContent = ROUTES[name].title;
    const my = ++seq;
    view().innerHTML = `<div class="panel"><div class="empty empty-sm"><span class="spin"></span><p>正在加载…</p></div></div>`;
    try {
      await ROUTES[name].render(r, my);
    } catch (err) {
      if (my !== seq) return;
      if (err && (err.status === 401 || err.code === 'unauthorized')) { showLogin(); return; }
      view().innerHTML = errorPanel(err);
      const retry = view().querySelector('[data-act="retry"]');
      if (retry) retry.addEventListener('click', render);
    }
  }

  function isCurrent(my) { return my === seq && current === parseHash().name; }

  /* ================= 概览 ================= */

  function statCard(label, value, sub, cls, link) {
    return `<div class="stat">
      <span class="stat-label">${esc(label)}</span>
      <span class="stat-value ${cls || ''}">${value}</span>
      ${sub ? `<span class="stat-sub">${sub}</span>` : ''}
      ${link ? `<a class="stat-link" href="${link.href}">${esc(link.label)}</a>` : ''}
    </div>`;
  }

  async function renderOverview(r, my) {
    const ov = await api.get('/api/admin/overview');
    if (!isCurrent(my)) return;
    const c = ov.cache || {};
    const pending = ov.pending || [];
    const errors = ov.recentErrors || [];
    const scan = ov.lastScan;
    const limitPct = c.limitBytes > 0 ? Math.min(100, Math.round((c.totalBytes / c.limitBytes) * 100)) : 0;

    const pendingHTML = pending.length
      ? pending.map((p) => `<a class="adm-list-item" href="${esc(p.href || '#/overview')}">
            <span>${esc(p.label)}</span>
            <span class="badge badge-${p.kind === 'bad' ? 'bad' : 'warn'}">${Number(p.count) || 0}</span>
          </a>`).join('')
      : `<div class="note">${icon('check')}<span>当前没有待处理事项，曲库与曲源状态正常。</span></div>`;

    const scanHTML = scan
      ? `<dl class="kv">
          <dt>状态</dt><dd>${scan.status === 'running' ? '<span class="badge badge-warn"><span class="spin"></span>扫描中</span>' : scan.status === 'failed' ? badge('失败', 'bad') : badge('完成', 'ok')}</dd>
          <dt>曲源</dt><dd>${esc(scan.sourceName || '—')}</dd>
          <dt>开始时间</dt><dd>${esc(fmtDateTime(scan.startedAt))}</dd>
          <dt>进度</dt><dd>${Number(scan.processed) || 0} / ${Number(scan.total) || 0}</dd>
          <dt>结果</dt><dd>新增 ${Number(scan.added) || 0} · 更新 ${Number(scan.updated) || 0} · 失效 ${Number(scan.removed) || 0} · 失败 ${Number(scan.failed) || 0}</dd>
          <dt>说明</dt><dd>${esc(scan.message || '—')}</dd>
        </dl>`
      : `<div class="note">${icon('info')}<span>还没有扫描记录。请先在「曲源」中添加本地目录或 WebDAV 曲库并开始扫描。</span></div>`;

    const errHTML = errors.length
      ? errors.map((l) => `<div class="adm-list-item">
          <span><span class="badge badge-mute">${esc(l.area)}</span> ${esc(l.message)}</span>
          <span class="adm-mono">${esc(fmtRel(l.at))}</span>
        </div>`).join('')
      : `<div class="note">${icon('check')}<span>最近没有错误日志。</span></div>`;

    view().innerHTML = `
      <div class="panel">
        <div class="adm-bar">
          <div class="adm-tools">
            ${ov.scanning ? '<span class="badge badge-warn"><span class="spin"></span>正在扫描曲库</span>' : '<span class="badge badge-ok"><span class="dot"></span>服务运行中</span>'}
            <span class="adm-mono">${esc(version || ov.version || '')}</span>
          </div>
          <div class="adm-tools">
            <button class="btn btn-ghost btn-sm" type="button" data-act="refresh">${icon('refresh')}<span>刷新</span></button>
            <button class="btn btn-primary btn-sm" type="button" data-act="backup-now">${icon('archive')}<span>立即备份</span></button>
            <a class="btn btn-ghost btn-sm" href="#/sources">${icon('folder')}<span>曲源管理</span></a>
          </div>
        </div>
      </div>

      <div class="adm-cards">
        ${statCard('曲目', Number(ov.tracks) || 0, `可用 ${Number(ov.tracksAvailable) || 0} · 专辑 ${Number(ov.albums) || 0} · 歌手 ${Number(ov.artists) || 0}`, '', { href: '#/tracks', label: '管理音乐' })}
        ${statCard('播放与收藏', Number(ov.plays) || 0, `收藏 ${Number(ov.likes) || 0} · 歌单 ${Number(ov.playlists) || 0}`, '', { href: '#/diagnostics', label: '播放诊断' })}
        ${statCard('用户与曲源', Number(ov.users) || 0, `账号 ${Number(ov.users) || 0} 个 · 曲源 ${Number(ov.sources) || 0} 个`, '', { href: '#/users', label: '用户管理' })}
        ${statCard('数据库', esc(fmtBytes(ov.dbSize)), `运行 ${esc(fmtUptime(ov.uptimeSeconds))} · Go ${esc(ov.goVersion || '')}`, '', { href: '#/backup', label: '备份与恢复' })}
      </div>

      <div class="adm-grid">
        <div class="panel">
          <div class="panel-head"><h2>待处理</h2><a class="link" href="#/tracks?filter=unavailable">查看失效曲目</a></div>
          <div class="adm-list">${pendingHTML}</div>
        </div>
        <div class="panel">
          <div class="panel-head"><h2>缓存占用</h2><a class="link" href="#/storage">存储管理</a></div>
          <div class="stat">
            <span class="stat-label">合计 / 上限</span>
            <span class="stat-value">${esc(fmtBytes(c.totalBytes))}<small>/ ${esc(fmtBytes(c.limitBytes))}</small></span>
            <div class="bar"><span style="width:${limitPct}%"></span></div>
            <span class="stat-sub">转码 ${Number(c.transcodeFiles) || 0} 个 · 封面 ${Number(c.coverFiles) || 0} 个 · 磁盘剩余 ${esc(fmtBytes(c.freeBytes))}</span>
          </div>
        </div>
      </div>

      <div class="adm-grid">
        <div class="panel">
          <div class="panel-head"><h2>最近扫描</h2><a class="link" href="#/sources">曲源列表</a></div>
          ${scanHTML}
        </div>
        <div class="panel">
          <div class="panel-head"><h2>最近错误</h2><a class="link" href="#/logs?level=error">全部日志</a></div>
          <div class="adm-list">${errHTML}</div>
        </div>
      </div>`;

    bindClick(view(), '[data-act="refresh"]', () => render());
    bindClick(view(), '[data-act="backup-now"]', async (el) => {
      el.disabled = true;
      try {
        const f = await api.post('/api/admin/backups');
        toast('已创建备份：' + f.name);
        render();
      } catch (err) {
        el.disabled = false;
        toast((err && err.message) || '备份失败', { kind: 'warn' });
      }
    });
    if (ov.scanning) poll(() => render({ keepDrawer: true }), 2500);
  }

  /* ================= 曲源管理 ================= */

  async function renderSources(r, my) {
    const res = await api.get('/api/admin/sources');
    if (!isCurrent(my)) return;
    const list = res.items || [];
    const scanning = list.some((s) => s.scanning);

    const rows = list.map((s) => {
      const loc = s.type === 'local'
        ? `<span class="adm-mono">${esc(s.rootPath || '—')}</span>`
        : `<span class="adm-mono">${esc(s.url || '—')}</span><br><span class="muted adm-mono">${esc(s.remotePath || '/')}</span>`;
      const statusText = s.statusMessage || s.lastScanError || '';
      return `<tr>
        <td>
          <div class="strong">${esc(s.name)}</div>
          <div class="muted">${s.type === 'local' ? '本地目录' : 'WebDAV'}${s.scanInterval > 0 ? ' · 每 ' + Number(s.scanInterval) + ' 分钟' : ''}</div>
        </td>
        <td>${sourceStatusBadge(s)}${statusText ? `<div class="muted adm-clip" title="${esc(statusText)}">${esc(statusText)}</div>` : ''}</td>
        <td>${loc}</td>
        <td>${s.lastScanAt ? esc(fmtRel(s.lastScanAt)) : '<span class="muted">从未</span>'}</td>
        <td>
          <div class="row-actions">
            <button class="btn btn-ghost btn-sm" type="button" data-act="test" data-id="${s.id}">测试</button>
            <button class="btn btn-ghost btn-sm" type="button" data-act="scan" data-id="${s.id}" ${s.enabled ? '' : 'disabled'}>扫描</button>
            <button class="btn btn-ghost btn-sm" type="button" data-act="browse" data-id="${s.id}">浏览</button>
            <button class="btn btn-ghost btn-sm" type="button" data-act="jobs" data-id="${s.id}">记录</button>
            <button class="btn btn-ghost btn-sm" type="button" data-act="edit" data-id="${s.id}">编辑</button>
            <button class="btn btn-danger-ghost btn-sm" type="button" data-act="delete" data-id="${s.id}">删除</button>
          </div>
        </td>
      </tr>`;
    }).join('');

    view().innerHTML = `
      <div class="panel">
        <div class="adm-bar">
          <div class="adm-tools">
            <span class="badge badge-mute">共 ${list.length} 个曲源</span>
            ${scanning ? '<span class="badge badge-warn"><span class="spin"></span>正在扫描</span>' : ''}
          </div>
          <div class="adm-tools">
            <button class="btn btn-ghost btn-sm" type="button" data-act="refresh">${icon('refresh')}<span>刷新</span></button>
            <button class="btn btn-primary btn-sm" type="button" data-act="new">${icon('plus')}<span>新建曲源</span></button>
          </div>
        </div>
        <div class="table-wrap">
          <table class="table">
            <thead><tr><th>曲源</th><th>状态</th><th>位置</th><th>最近扫描</th><th style="text-align:right">操作</th></tr></thead>
            <tbody>${rows || `<tr><td colspan="5"><div class="empty empty-sm"><h2>还没有曲源</h2><p>添加本地音乐目录（只读挂载）或 WebDAV 曲库，然后开始扫描。</p><button class="btn btn-primary btn-sm" type="button" data-act="new">新建曲源</button></div></td></tr>`}</tbody>
          </table>
        </div>
      </div>
      <div class="note">${icon('info')}<span>本地曲源只读取文件，不会修改或删除原始音乐。WebDAV 曲源在播放时按需代理读取，不会把整个曲库下载到服务器；转码结果会缓存在服务器。</span></div>`;

    bindClick(view(), '[data-act="refresh"]', () => render());
    bindClick(view(), '[data-act="new"]', () => openSourceDrawer(null));
    bindClick(view(), '[data-act="edit"]', (el) => {
      const src = list.find((x) => String(x.id) === el.dataset.id);
      if (src) openSourceDrawer(src);
    });
    bindClick(view(), '[data-act="test"]', async (el) => {
      el.disabled = true;
      const id = el.dataset.id;
      try {
        const res2 = await api.post('/api/admin/sources/' + id + '/test');
        toast((res2.message || '连接成功') + (res2.count != null ? '（' + res2.count + ' 首）' : ''));
      } catch (err) {
        toast((err && err.message) || '连接测试失败', { kind: 'warn' });
      }
      el.disabled = false;
      if (isCurrent(my)) render();
    });
    bindClick(view(), '[data-act="scan"]', (el) => {
      const src = list.find((x) => String(x.id) === el.dataset.id);
      if (src) startScan(src);
    });
    bindClick(view(), '[data-act="browse"]', (el) => {
      const src = list.find((x) => String(x.id) === el.dataset.id);
      if (src) openBrowse(src, '/');
    });
    bindClick(view(), '[data-act="jobs"]', (el) => {
      const src = list.find((x) => String(x.id) === el.dataset.id);
      if (src) openJobsDrawer(src);
    });
    bindClick(view(), '[data-act="delete"]', async (el) => {
      const src = list.find((x) => String(x.id) === el.dataset.id);
      if (!src) return;
      const ok = await confirm({
        title: '删除曲源',
        text: '将删除曲源「' + src.name + '」及其全部曲目记录、歌单关联与播放记录。原始音乐文件不会被删除。',
        confirmLabel: '删除',
        danger: true
      });
      if (!ok) return;
      try {
        await api.del('/api/admin/sources/' + src.id);
        toast('已删除曲源');
        render();
      } catch (err) {
        toast((err && err.message) || '删除失败', { kind: 'warn' });
      }
    });
    if (scanning) poll(() => render({ keepDrawer: true }), 2500);
  }

  function openSourceDrawer(src) {
    const isNew = !src;
    const s = src || { name: '', type: 'local', rootPath: '', url: '', username: '', remotePath: '/', scanInterval: 0, enabled: true, allowCache: true, allowTranscode: true, hasPassword: false };
    const isWebdav = s.type === 'webdav';

    const body = `
      <label class="field"><span class="field-label">曲源名称</span><input id="src-name" type="text" maxlength="60" value="${esc(s.name)}" placeholder="例如：本地音乐 / OpenList"></label>
      <div class="field"><span class="field-label">类型</span>
        <div class="seg" id="src-type">
          <button class="seg-btn${isWebdav ? '' : ' is-on'}" type="button" data-type="local">本地目录</button>
          <button class="seg-btn${isWebdav ? ' is-on' : ''}" type="button" data-type="webdav">WebDAV</button>
        </div>
      </div>
      <div id="src-local" class="adm-list" ${isWebdav ? 'hidden' : ''}>
        <label class="field"><span class="field-label">本地目录（服务器/容器内绝对路径）</span><input id="src-root" type="text" value="${esc(s.rootPath || '')}" placeholder="/music" spellcheck="false"></label>
        <div class="note">${icon('info')}<span>Docker 部署时请把宿主机音乐目录只读挂载到容器（例如 <span class="adm-mono">/music</span>），这里填写容器内路径。目录必须对容器运行用户可读。</span></div>
      </div>
      <div id="src-webdav" class="adm-list" ${isWebdav ? '' : 'hidden'}>
        <label class="field"><span class="field-label">WebDAV 地址</span><input id="src-url" type="url" value="${esc(s.url || '')}" placeholder="https://openlist.example.com/dav" spellcheck="false"></label>
        <div class="form-grid">
          <label class="field"><span class="field-label">用户名</span><input id="src-user" type="text" value="${esc(s.username || '')}" autocomplete="off" spellcheck="false"></label>
          <label class="field"><span class="field-label">密码</span><input id="src-pass" type="password" value="" autocomplete="new-password" placeholder="${s.hasPassword ? '已保存，留空保持不变' : '可选'}"></label>
          <label class="field full"><span class="field-label">远程根目录</span><input id="src-remote" type="text" value="${esc(s.remotePath || '/')}" placeholder="/" spellcheck="false"></label>
        </div>
        <div class="note">${icon('info')}<span>密码使用 AES-256-GCM 加密保存在服务器数据库中，不会回传给浏览器。播放时由服务器代理读取，不会下载整个曲库。</span></div>
      </div>
      <div class="form-grid">
        <label class="field"><span class="field-label">自动扫描间隔（分钟，0 为关闭）</span><input id="src-interval" type="number" min="0" max="10080" value="${Number(s.scanInterval) || 0}"></label>
        <div class="field"><span class="field-label">选项</span>
          <div class="checks">
            <label class="check"><input id="src-enabled" type="checkbox" ${s.enabled ? 'checked' : ''}><span>启用</span></label>
            <label class="check"><input id="src-cache" type="checkbox" ${s.allowCache ? 'checked' : ''}><span>允许缓存</span></label>
            <label class="check"><input id="src-transcode" type="checkbox" ${s.allowTranscode ? 'checked' : ''}><span>允许转码</span></label>
          </div>
        </div>
      </div>
      <div id="src-test-result"></div>`;

    openDrawer({
      title: isNew ? '新建曲源' : '编辑曲源 · ' + s.name,
      body,
      foot: `<button class="btn btn-ghost btn-sm" type="button" data-act="cancel">取消</button>
        ${isNew ? '' : '<button class="btn btn-ghost btn-sm" type="button" data-act="test">测试连接</button>'}
        <button class="btn btn-primary btn-sm" type="button" data-act="save">保存</button>`,
      onMount(el) {
        let type = s.type || 'local';
        el.querySelectorAll('#src-type .seg-btn').forEach((b) => {
          b.addEventListener('click', () => {
            type = b.dataset.type;
            el.querySelectorAll('#src-type .seg-btn').forEach((x) => x.classList.toggle('is-on', x === b));
            el.querySelector('#src-local').hidden = type !== 'local';
            el.querySelector('#src-webdav').hidden = type !== 'webdav';
          });
        });
        el.querySelector('[data-act="cancel"]').addEventListener('click', closeDrawer);
        const testBtn = el.querySelector('[data-act="test"]');
        if (testBtn) {
          testBtn.addEventListener('click', async () => {
            testBtn.disabled = true;
            const box = el.querySelector('#src-test-result');
            box.innerHTML = `<div class="test-result"><span><span class="spin"></span> 正在连接…</span></div>`;
            try {
              const res = await api.post('/api/admin/sources/' + s.id + '/test');
              box.innerHTML = `<div class="test-result"><strong>连接成功</strong><span>${esc(res.message || '')}${res.count != null ? '（' + Number(res.count) + ' 首）' : ''}</span></div>`;
              toast('连接成功');
            } catch (err) {
              box.innerHTML = `<div class="note note-warn">${icon('info')}<span>${esc((err && err.message) || '连接失败')}</span></div>`;
            }
            testBtn.disabled = false;
          });
        }
        el.querySelector('[data-act="save"]').addEventListener('click', async (ev) => {
          const btn = ev.currentTarget;
          const payload = {
            name: el.querySelector('#src-name').value.trim(),
            type,
            rootPath: type === 'local' ? el.querySelector('#src-root').value.trim() : '',
            url: type === 'webdav' ? el.querySelector('#src-url').value.trim() : '',
            username: type === 'webdav' ? el.querySelector('#src-user').value.trim() : '',
            password: type === 'webdav' ? el.querySelector('#src-pass').value : '',
            remotePath: type === 'webdav' ? el.querySelector('#src-remote').value.trim() : '',
            scanInterval: Math.max(0, parseInt(el.querySelector('#src-interval').value, 10) || 0),
            enabled: el.querySelector('#src-enabled').checked,
            allowCache: el.querySelector('#src-cache').checked,
            allowTranscode: el.querySelector('#src-transcode').checked
          };
          if (!payload.name) { toast('请填写曲源名称', { kind: 'warn' }); return; }
          if (type === 'local' && !payload.rootPath) { toast('请填写本地目录路径', { kind: 'warn' }); return; }
          if (type === 'webdav' && !payload.url) { toast('请填写 WebDAV 地址', { kind: 'warn' }); return; }
          btn.disabled = true;
          try {
            if (isNew) await api.post('/api/admin/sources', payload);
            else await api.put('/api/admin/sources/' + s.id, payload);
            toast(isNew ? '曲源已创建' : '曲源已保存');
            closeDrawer();
            render();
          } catch (err) {
            btn.disabled = false;
            toast((err && err.message) || '保存失败', { kind: 'warn' });
          }
        });
      }
    });
  }

  async function startScan(src) {
    let jobId;
    try {
      const res = await api.post('/api/admin/sources/' + src.id + '/scan');
      jobId = res.jobId;
    } catch (err) {
      toast((err && err.message) || '无法开始扫描', { kind: 'warn' });
      return;
    }
    toast('已开始扫描：' + src.name);
    openScanDrawer(src, jobId);
  }

  function openScanDrawer(src, jobId) {
    let stopped = false;
    let timer = null;
    const draw = (job) => {
      const j = job || {};
      const total = Number(j.total) || 0, processed = Number(j.processed) || 0;
      const pct = total > 0 ? Math.min(100, Math.round((processed / total) * 100)) : (j.status === 'done' ? 100 : 0);
      const running = j.status === 'running';
      const body = `
        <dl class="kv">
          <dt>曲源</dt><dd>${esc(src.name)}</dd>
          <dt>任务编号</dt><dd>#${esc(String(j.id || jobId || '—'))}</dd>
          <dt>状态</dt><dd>${running ? '<span class="badge badge-warn"><span class="spin"></span>扫描中</span>' : j.status === 'failed' ? badge('失败', 'bad') : badge('完成', 'ok')}</dd>
          <dt>开始时间</dt><dd>${esc(fmtDateTime(j.startedAt))}</dd>
          <dt>结束时间</dt><dd>${j.finishedAt ? esc(fmtDateTime(j.finishedAt)) : '—'}</dd>
        </dl>
        <div class="bar"><span style="width:${pct}%"></span></div>
        <div class="adm-sub">${processed} / ${total}（${pct}%）</div>
        <div class="adm-cards" style="grid-template-columns:repeat(4,minmax(0,1fr))">
          <div class="stat"><span class="stat-label">新增</span><span class="stat-value">${Number(j.added) || 0}</span></div>
          <div class="stat"><span class="stat-label">更新</span><span class="stat-value">${Number(j.updated) || 0}</span></div>
          <div class="stat"><span class="stat-label">失效</span><span class="stat-value">${Number(j.removed) || 0}</span></div>
          <div class="stat"><span class="stat-label">失败</span><span class="stat-value ${Number(j.failed) > 0 ? 'stat-bad' : ''}">${Number(j.failed) || 0}</span></div>
        </div>
        <div class="note">${icon('info')}<span>${esc(j.message || '等待扫描进度…')}</span></div>
        ${j.log ? `<pre class="adm-pre">${esc(j.log)}</pre>` : ''}`;
      openDrawer({ title: '扫描任务', body, foot: `<button class="btn btn-ghost btn-sm" type="button" data-act="close">关闭</button>` });
      const el = document.getElementById('adm-drawer');
      const stopAndClose = () => {
        stopped = true;
        clearTimeout(timer);
        closeDrawer();
        if (current === 'sources') render();
      };
      const closeBtn = el.querySelector('[data-act="close"]');
      if (closeBtn) closeBtn.addEventListener('click', stopAndClose);
      const xBtn = el.querySelector('[data-drawer-close]');
      if (xBtn) xBtn.addEventListener('click', stopAndClose);
      if (running && !stopped) {
        timer = setTimeout(async () => {
          try {
            const res = await api.get('/api/admin/scans?sourceId=' + src.id);
            if (stopped) return;
            if (res.latest) draw(res.latest);
            else pollJob();
          } catch (e) { if (!stopped) pollJob(); }
        }, 1200);
      }
      function pollJob() {
        if (stopped) return;
        timer = setTimeout(async () => {
          try {
            const res = await api.get('/api/admin/scans?sourceId=' + src.id);
            if (stopped) return;
            if (res.latest) draw(res.latest); else pollJob();
          } catch (e) { if (!stopped) pollJob(); }
        }, 2000);
      }
    };
    api.get('/api/admin/scans?sourceId=' + src.id)
      .then((res) => draw(res.latest || { id: jobId, status: 'running', startedAt: Date.now() }))
      .catch(() => draw({ id: jobId, status: 'running', startedAt: Date.now() }));
  }

  async function openJobsDrawer(src) {
    openDrawer({
      title: '扫描记录 · ' + src.name,
      body: `<div class="empty empty-sm"><span class="spin"></span><p>正在加载…</p></div>`,
      foot: `<button class="btn btn-ghost btn-sm" type="button" data-drawer-close>关闭</button>`
    });
    const el = document.getElementById('adm-drawer');
    const closeBtn = el.querySelector('.adm-drawer-foot [data-drawer-close]');
    if (closeBtn) closeBtn.addEventListener('click', closeDrawer);
    try {
      const res = await api.get('/api/admin/sources/' + src.id + '/jobs');
      const items = res.items || [];
      const rows = items.map((j) => `<tr>
          <td>#${j.id}</td>
          <td>${j.status === 'running' ? '<span class="badge badge-warn"><span class="spin"></span>扫描中</span>' : j.status === 'failed' ? badge('失败', 'bad') : badge('完成', 'ok')}</td>
          <td>${esc(fmtDateTime(j.startedAt))}</td>
          <td class="num">${j.processed}/${j.total}</td>
          <td class="num">+${j.added} / ~${j.updated} / -${j.removed} / !${j.failed}</td>
          <td class="muted">${esc(j.message || '')}</td>
        </tr>`).join('');
      el.querySelector('.adm-drawer-body').innerHTML = `
        <div class="table-wrap">
          <table class="table">
            <thead><tr><th>编号</th><th>状态</th><th>开始时间</th><th class="num">进度</th><th class="num">结果</th><th>说明</th></tr></thead>
            <tbody>${rows || '<tr><td colspan="6"><div class="empty empty-sm"><p>暂无扫描记录</p></div></td></tr>'}</tbody>
          </table>
        </div>`;
    } catch (err) {
      el.querySelector('.adm-drawer-body').innerHTML = `<div class="note note-warn">${icon('info')}<span>${esc((err && err.message) || '读取失败')}</span></div>`;
    }
  }

  async function openBrowse(src, path) {
    openDrawer({
      title: '浏览曲源 · ' + src.name,
      body: `<div class="empty empty-sm"><span class="spin"></span><p>正在读取目录…</p></div>`,
      foot: `<button class="btn btn-ghost btn-sm" type="button" data-drawer-close>关闭</button>`
    });
    const el = document.getElementById('adm-drawer');
    const closeBtn = el.querySelector('.adm-drawer-foot [data-drawer-close]');
    if (closeBtn) closeBtn.addEventListener('click', closeDrawer);
    try {
      const res = await api.get('/api/admin/sources/' + src.id + '/browse?path=' + encodeURIComponent(path || '/'));
      const cur = res.path || '/';
      const items = res.items || [];
      const parent = cur === '/' || cur === '' ? '' : cur.replace(/\/[^/]+\/?$/, '') || '/';
      const rows = items.map((it) => {
        const isDir = !!it.isDir;
        return `<tr ${isDir ? 'data-dir="' + esc(it.path) + '"' : ''}>
          <td>${isDir ? icon('folder') : icon('music')} <span>${esc(it.name)}</span></td>
          <td class="muted">${isDir ? '目录' : (it.audio ? '音频' : '文件')}</td>
          <td class="num muted">${isDir ? '' : esc(fmtBytes(it.size))}</td>
        </tr>`;
      }).join('');
      el.querySelector('.adm-drawer-body').innerHTML = `
        <div class="adm-tools">
          ${cur !== '/' ? `<button class="btn btn-ghost btn-sm" type="button" data-dir="${esc(parent)}">${icon('arrowLeft')}<span>上一级</span></button>` : ''}
          <span class="adm-mono">${esc(cur)}</span>
        </div>
        <div class="table-wrap">
          <table class="table">
            <thead><tr><th>名称</th><th>类型</th><th class="num">大小</th></tr></thead>
            <tbody>${rows || '<tr><td colspan="3"><div class="empty empty-sm"><p>空目录</p></div></td></tr>'}</tbody>
          </table>
        </div>`;
      el.querySelectorAll('[data-dir]').forEach((row) => {
        row.style.cursor = 'pointer';
        row.addEventListener('click', () => openBrowse(src, row.dataset.dir));
      });
    } catch (err) {
      el.querySelector('.adm-drawer-body').innerHTML = `<div class="note note-warn">${icon('info')}<span>${esc((err && err.message) || '读取目录失败')}</span></div>`;
    }
  }

  /* ================= 音乐管理 ================= */

  async function renderTracks(r, my) {
    const q = r.params.q || '';
    const filter = r.params.filter || '';
    const offset = Math.max(0, parseInt(r.params.offset, 10) || 0);
    const limit = 50;
    const qs = new URLSearchParams();
    if (q) qs.set('q', q);
    if (filter) qs.set('filter', filter);
    qs.set('limit', String(limit));
    qs.set('offset', String(offset));
    const res = await api.get('/api/admin/tracks?' + qs.toString());
    if (!isCurrent(my)) return;
    const items = res.items || [];
    const total = Number(res.total) || 0;

    const rows = items.map((t) => `<tr>
        <td><img class="adm-thumb" src="api/covers/track/${encodeURIComponent(t.id)}" alt="" loading="lazy"></td>
        <td>
          <div class="strong">${esc(t.title)}</div>
          <div class="muted">${esc(t.artist || '未知歌手')}</div>
        </td>
        <td>${esc(t.album || '—')}</td>
        <td><span class="badge badge-mute">${esc(t.format || t.ext || '—')}</span>${t.quality ? `<div class="muted adm-mono">${esc(t.quality)}</div>` : ''}</td>
        <td>${esc(t.sourceName || '—')}${t.needsTranscode ? '<div class="muted">需转码</div>' : ''}</td>
        <td>${esc(t.added || '—')}</td>
        <td class="num">${Number(t.plays) || 0}</td>
        <td>${t.available ? badge('可用', 'ok') : badge('失效', 'bad')}</td>
        <td><div class="row-actions"><button class="btn btn-ghost btn-sm" type="button" data-act="detail" data-id="${esc(t.id)}">详情</button></div></td>
      </tr>`).join('');

    view().innerHTML = `
      <div class="panel">
        <div class="adm-bar">
          <form class="adm-search" id="trk-search">
            <input type="search" name="q" value="${esc(q)}" placeholder="搜索歌名、歌手、专辑或路径" aria-label="搜索曲目">
            <select name="filter" class="adm-select" aria-label="筛选">
              <option value=""${filter === '' ? ' selected' : ''}>全部曲目</option>
              <option value="unavailable"${filter === 'unavailable' ? ' selected' : ''}>仅失效曲目</option>
            </select>
            <button class="btn btn-primary btn-sm" type="submit">${icon('search')}<span>搜索</span></button>
          </form>
          <div class="adm-tools">
            <button class="btn btn-ghost btn-sm" type="button" data-act="refresh">${icon('refresh')}<span>刷新</span></button>
            <button class="btn btn-ghost btn-sm" type="button" data-act="extract-lyrics-all">${icon('lyrics')}<span>批量提取歌词</span></button>
            <button class="btn btn-danger-ghost btn-sm" type="button" data-act="cleanup">${icon('trash')}<span>清理失效记录</span></button>
          </div>
        </div>
        <div class="table-wrap">
          <table class="table">
            <thead><tr><th></th><th>曲目</th><th>专辑</th><th>格式</th><th>曲源</th><th>入库</th><th class="num">播放</th><th>状态</th><th></th></tr></thead>
            <tbody>${rows || `<tr><td colspan="9"><div class="empty empty-sm"><h2>没有匹配的曲目</h2><p>${total === 0 ? '曲库为空，请先在「曲源」中添加目录并扫描。' : '换个关键词或筛选条件再试。'}</p></div></td></tr>`}</tbody>
          </table>
        </div>
        <div class="adm-pager">
          <span>共 ${total} 条 · 当前 ${total === 0 ? 0 : offset + 1}–${Math.min(offset + limit, total)}</span>
          <div class="adm-tools">
            <button class="btn btn-ghost btn-sm" type="button" data-act="prev" ${offset <= 0 ? 'disabled' : ''}>上一页</button>
            <button class="btn btn-ghost btn-sm" type="button" data-act="next" ${offset + limit >= total ? 'disabled' : ''}>下一页</button>
          </div>
        </div>
      </div>`;

    const form = view().querySelector('#trk-search');
    form.addEventListener('submit', (e) => {
      e.preventDefault();
      const fd = new FormData(form);
      const params = new URLSearchParams();
      const nq = String(fd.get('q') || '').trim();
      const nf = String(fd.get('filter') || '');
      if (nq) params.set('q', nq);
      if (nf) params.set('filter', nf);
      const s = params.toString();
      go('#/tracks' + (s ? '?' + s : ''));
    });
    bindClick(view(), '[data-act="refresh"]', () => render());
    bindClick(view(), '[data-act="prev"]', () => {
      const params = new URLSearchParams();
      if (q) params.set('q', q);
      if (filter) params.set('filter', filter);
      params.set('offset', String(Math.max(0, offset - limit)));
      go('#/tracks?' + params.toString());
    });
    bindClick(view(), '[data-act="next"]', () => {
      const params = new URLSearchParams();
      if (q) params.set('q', q);
      if (filter) params.set('filter', filter);
      params.set('offset', String(offset + limit));
      go('#/tracks?' + params.toString());
    });
    bindClick(view(), '[data-act="cleanup"]', async () => {
      const ok = await confirm({
        title: '清理失效曲目记录',
        text: '将删除所有已失效（文件缺失）曲目的数据库记录，以及它们在歌单、收藏、播放记录中的关联。原始文件不会被删除。',
        confirmLabel: '清理',
        danger: true
      });
      if (!ok) return;
      try {
        const res2 = await api.post('/api/admin/tracks/cleanup');
        toast('已清理 ' + (Number(res2.removed) || 0) + ' 条失效记录');
        render();
      } catch (err) {
        toast((err && err.message) || '清理失败', { kind: 'warn' });
      }
    });
    bindClick(view(), '[data-act="extract-lyrics-all"]', async (el) => {
      const ok = await confirm({
        title: '批量重新提取内嵌歌词',
        text: '将重新读取曲库中所有歌曲的内嵌歌词（MP3 ID3 USLT/SYLT、FLAC/M4A/OGG/OPUS 标签）。手动编辑的歌词与同名 .lrc 仍保持更高优先级，不会被覆盖。',
        confirmLabel: '开始提取'
      });
      if (!ok) return;
      const oldHtml = el.innerHTML;
      el.disabled = true;
      el.innerHTML = '<span class="spin"></span><span>正在提取…</span>';
      try {
        const res2 = await api.post('/api/admin/lyrics/extract', {});
        toast('已处理 ' + (Number(res2.total) || 0) + ' 首，成功 ' + (Number(res2.updated) || 0) + ' 首' + (Number(res2.failed) ? '，失败 ' + res2.failed + ' 首' : ''));
        render();
      } catch (err) {
        el.disabled = false;
        el.innerHTML = oldHtml;
        toast((err && err.message) || '批量提取歌词失败', { kind: 'warn' });
      }
    });
    bindClick(view(), '[data-act="detail"]', (el) => openTrackDrawer(el.dataset.id));
  }

  async function openTrackDrawer(id) {
    openDrawer({
      title: '曲目详情',
      body: `<div class="empty empty-sm"><span class="spin"></span><p>正在加载…</p></div>`,
      foot: `<button class="btn btn-ghost btn-sm" type="button" data-drawer-close>关闭</button>`
    });
    const el = document.getElementById('adm-drawer');
    const closeBtn = el.querySelector('.adm-drawer-foot [data-drawer-close]');
    if (closeBtn) closeBtn.addEventListener('click', closeDrawer);
    try {
      const res = await api.get('/api/admin/tracks/' + encodeURIComponent(id));
      const t = res.track;
      const lyr = res.lyrics || {};
      const srcLabel = lyr.source === 'manual' ? '手动编辑' : lyr.source === 'file' ? '同名 .lrc 文件' : lyr.source === 'embedded' ? '内嵌标签' : '暂无歌词';
      const body = `
        <div class="adm-tools">
          <img class="adm-thumb" style="width:56px;height:56px" src="api/covers/track/${encodeURIComponent(t.id)}" alt="">
          <div>
            <div class="strong">${esc(t.title)}</div>
            <div class="muted">${esc(t.artist || '未知歌手')} · ${esc(t.album || '未知专辑')}</div>
          </div>
        </div>
        <dl class="kv">
          <dt>曲目 ID</dt><dd>${esc(t.id)}</dd>
          <dt>曲源</dt><dd>${esc(t.sourceName || '—')}（${t.source === 'local' ? '本地' : 'WebDAV'}）</dd>
          <dt>文件路径</dt><dd class="adm-mono">${esc(res.sourcePath || t.path || '—')}</dd>
          <dt>格式</dt><dd>${esc(t.format || '—')}${t.quality ? ' · ' + esc(t.quality) : ''}${t.bitrate ? ' · ' + Math.round(t.bitrate / 1000) + ' kbps' : ''}</dd>
          <dt>时长 / 大小</dt><dd>${esc(fmtDuration(t.duration))} · ${esc(fmtBytes(t.size))}</dd>
          <dt>入库 / 播放</dt><dd>${esc(t.added || '—')} · ${Number(t.plays) || 0} 次</dd>
          <dt>状态</dt><dd>${t.available ? badge('可用', 'ok') : badge('失效', 'bad')}${res.metaLocked ? ' ' + badge('元数据已锁定', 'warn') : ''}${t.needsTranscode ? ' ' + badge('需转码', 'mute') : ''}</dd>
        </dl>

        <div class="panel-head"><h2>编辑元数据</h2></div>
        <div class="form-grid">
          <label class="field full"><span class="field-label">标题</span><input id="trk-title" type="text" value="${esc(t.title)}"></label>
          <label class="field"><span class="field-label">歌手</span><input id="trk-artist" type="text" value="${esc(t.artist || '')}"></label>
          <label class="field"><span class="field-label">专辑</span><input id="trk-album" type="text" value="${esc(t.album || '')}"></label>
          <label class="field"><span class="field-label">专辑艺术家</span><input id="trk-albumartist" type="text" value="${esc(t.albumArtist || '')}"></label>
          <label class="field"><span class="field-label">流派</span><input id="trk-genre" type="text" value="${esc(t.genre || '')}"></label>
          <label class="field"><span class="field-label">年份</span><input id="trk-year" type="number" min="0" max="9999" value="${Number(t.year) || 0}"></label>
          <label class="field"><span class="field-label">音轨号</span><input id="trk-no" type="number" min="0" max="999" value="${Number(t.no) || 0}"></label>
          <label class="field"><span class="field-label">碟号</span><input id="trk-disc" type="number" min="0" max="99" value="${Number(t.disc) || 0}"></label>
        </div>
        <div class="adm-tools">
          <button class="btn btn-primary btn-sm" type="button" data-act="save-meta">保存元数据</button>
          <button class="btn btn-ghost btn-sm" type="button" data-act="reprocess">重新读取文件元数据</button>
        </div>

        <div class="panel-head"><h2>歌词</h2><span class="badge badge-mute">来源：${esc(srcLabel)}</span></div>
        <textarea id="trk-lyrics" class="ta" placeholder="支持 LRC 时间标签，例如 [00:12.34]歌词内容">${esc(lyr.content || '')}</textarea>
        <div class="adm-tools">
          <button class="btn btn-primary btn-sm" type="button" data-act="save-lyrics">保存歌词</button>
          <button class="btn btn-ghost btn-sm" type="button" data-act="extract-lyrics">重新提取内嵌歌词</button>
          <button class="btn btn-ghost btn-sm" type="button" data-act="clear-lyrics">清除手动歌词</button>
        </div>
        <div class="adm-tools" style="margin-top:8px">
          <button class="btn btn-danger-ghost btn-sm" type="button" data-act="delete">删除曲目记录</button>
        </div>`;
      el.querySelector('.adm-drawer-body').innerHTML = body;

      const q = (sel) => el.querySelector(sel);
      q('[data-act="save-meta"]').addEventListener('click', async (ev) => {
        const btn = ev.currentTarget;
        btn.disabled = true;
        try {
          await api.patch('/api/admin/tracks/' + encodeURIComponent(id), {
            title: q('#trk-title').value.trim(),
            artist: q('#trk-artist').value.trim(),
            album: q('#trk-album').value.trim(),
            albumArtist: q('#trk-albumartist').value.trim(),
            genre: q('#trk-genre').value.trim(),
            year: parseInt(q('#trk-year').value, 10) || 0,
            trackNo: parseInt(q('#trk-no').value, 10) || 0,
            discNo: parseInt(q('#trk-disc').value, 10) || 0
          });
          toast('元数据已保存');
          if (current === 'tracks') render({ keepDrawer: true });
        } catch (err) {
          toast((err && err.message) || '保存失败', { kind: 'warn' });
        }
        btn.disabled = false;
      });
      q('[data-act="reprocess"]').addEventListener('click', async (ev) => {
        const btn = ev.currentTarget;
        btn.disabled = true;
        try {
          await api.post('/api/admin/tracks/' + encodeURIComponent(id) + '/reprocess');
          toast('已重新读取文件元数据');
          openTrackDrawer(id);
          if (current === 'tracks') render({ keepDrawer: true });
        } catch (err) {
          btn.disabled = false;
          toast((err && err.message) || '重新读取失败', { kind: 'warn' });
        }
      });
      q('[data-act="save-lyrics"]').addEventListener('click', async (ev) => {
        const btn = ev.currentTarget;
        btn.disabled = true;
        try {
          await api.put('/api/admin/tracks/' + encodeURIComponent(id) + '/lyrics', { content: q('#trk-lyrics').value });
          toast('歌词已保存');
          openTrackDrawer(id);
        } catch (err) {
          btn.disabled = false;
          toast((err && err.message) || '保存歌词失败', { kind: 'warn' });
        }
      });
      q('[data-act="extract-lyrics"]').addEventListener('click', async (ev) => {
        const btn = ev.currentTarget;
        btn.disabled = true;
        try {
          const res2 = await api.post('/api/admin/tracks/' + encodeURIComponent(id) + '/lyrics/extract');
          toast(res2.embeddedLength ? '已重新提取内嵌歌词（' + res2.embeddedLength + ' 字符）' : '未找到内嵌歌词');
          openTrackDrawer(id);
          if (current === 'tracks') render({ keepDrawer: true });
        } catch (err) {
          btn.disabled = false;
          toast((err && err.message) || '提取内嵌歌词失败', { kind: 'warn' });
        }
      });
      q('[data-act="clear-lyrics"]').addEventListener('click', async () => {
        const ok = await confirm({ title: '清除手动歌词', text: '将删除手动编辑的歌词，恢复使用同名 .lrc 文件或内嵌歌词。', confirmLabel: '清除', danger: true });
        if (!ok) return;
        try {
          await api.del('/api/admin/tracks/' + encodeURIComponent(id) + '/lyrics');
          toast('已清除手动歌词');
          openTrackDrawer(id);
        } catch (err) {
          toast((err && err.message) || '操作失败', { kind: 'warn' });
        }
      });
      q('[data-act="delete"]').addEventListener('click', async () => {
        const ok = await confirm({
          title: '删除曲目记录',
          text: '只删除数据库中的曲目记录及其歌单/收藏关联，不会删除原始音频文件。下次扫描曲源时会重新入库。',
          confirmLabel: '删除',
          danger: true
        });
        if (!ok) return;
        try {
          await api.del('/api/admin/tracks/' + encodeURIComponent(id));
          toast('已删除曲目记录');
          closeDrawer();
          if (current === 'tracks') render();
        } catch (err) {
          toast((err && err.message) || '删除失败', { kind: 'warn' });
        }
      });
    } catch (err) {
      el.querySelector('.adm-drawer-body').innerHTML = `<div class="note note-warn">${icon('info')}<span>${esc((err && err.message) || '读取失败')}</span></div>`;
    }
  }

  /* ================= 用户管理 ================= */

  async function renderUsers(r, my) {
    const res = await api.get('/api/admin/users');
    if (!isCurrent(my)) return;
    const list = res.items || [];
    const rows = list.map((u) => `<tr>
        <td><div class="strong">${esc(u.username)}</div><div class="muted">${esc(u.name || '')}</div></td>
        <td>${roleBadge(u.role)}</td>
        <td>${u.disabled ? badge('已停用', 'bad') : badge('正常', 'ok')}</td>
        <td>${esc(fmtDateTime(u.createdAt))}</td>
        <td>${u.lastLoginAt ? esc(fmtDateTime(u.lastLoginAt)) : '<span class="muted">从未登录</span>'}</td>
        <td><div class="row-actions">
          <button class="btn btn-ghost btn-sm" type="button" data-act="edit" data-id="${u.id}">编辑</button>
          <button class="btn btn-ghost btn-sm" type="button" data-act="reset" data-id="${u.id}">重置密码</button>
          <button class="btn btn-danger-ghost btn-sm" type="button" data-act="delete" data-id="${u.id}" ${me && u.id === me.id ? 'disabled' : ''}>删除</button>
        </div></td>
      </tr>`).join('');

    view().innerHTML = `
      <div class="panel">
        <div class="adm-bar">
          <div class="adm-tools"><span class="badge badge-mute">共 ${list.length} 个账号</span></div>
          <div class="adm-tools">
            <button class="btn btn-ghost btn-sm" type="button" data-act="refresh">${icon('refresh')}<span>刷新</span></button>
            <button class="btn btn-primary btn-sm" type="button" data-act="new">${icon('plus')}<span>新建用户</span></button>
          </div>
        </div>
        <div class="table-wrap">
          <table class="table">
            <thead><tr><th>账号</th><th>角色</th><th>状态</th><th>创建时间</th><th>最近登录</th><th style="text-align:right">操作</th></tr></thead>
            <tbody>${rows}</tbody>
          </table>
        </div>
      </div>
      <div class="note">${icon('info')}<span>管理员可管理曲源、音乐、用户、设置与备份；普通成员可使用曲库、歌单、收藏与跨设备播放记录；访客仅在后台开启访客访问后可用，只读浏览与播放。</span></div>`;

    bindClick(view(), '[data-act="refresh"]', () => render());
    bindClick(view(), '[data-act="new"]', openUserModal);
    bindClick(view(), '[data-act="edit"]', (el) => {
      const u = list.find((x) => String(x.id) === el.dataset.id);
      if (u) openUserDrawer(u);
    });
    bindClick(view(), '[data-act="reset"]', async (el) => {
      const u = list.find((x) => String(x.id) === el.dataset.id);
      if (!u) return;
      const ok = await confirm({ title: '重置密码', text: '将为用户「' + u.username + '」生成新的随机密码，并强制其所有设备退出登录。', confirmLabel: '重置', danger: true });
      if (!ok) return;
      try {
        const res2 = await api.post('/api/admin/users/' + u.id + '/reset-password');
        modal({
          title: '新密码已生成',
          html: `<p class="modal-text">请立即把新密码交给用户，关闭后将无法再次查看。</p>
            <div class="note" style="margin-top:12px"><span class="adm-mono" id="new-pw">${esc(res2.password)}</span></div>`,
          actions: [
            { label: '复制密码', onClick: () => { copyText(res2.password); return false; } },
            { label: '完成', kind: 'primary' }
          ]
        });
      } catch (err) {
        toast((err && err.message) || '重置失败', { kind: 'warn' });
      }
    });
    bindClick(view(), '[data-act="delete"]', async (el) => {
      const u = list.find((x) => String(x.id) === el.dataset.id);
      if (!u) return;
      const ok = await confirm({
        title: '删除用户',
        text: '将删除账号「' + u.username + '」及其歌单、收藏、播放记录与偏好设置，操作不可恢复。',
        confirmLabel: '删除',
        danger: true
      });
      if (!ok) return;
      try {
        await api.del('/api/admin/users/' + u.id);
        toast('已删除用户');
        render();
      } catch (err) {
        toast((err && err.message) || '删除失败', { kind: 'warn' });
      }
    });
  }

  function openUserModal() {
    modal({
      title: '新建用户',
      html: `<div class="adm-list">
          <label class="field"><span class="field-label">用户名</span><input id="nu-username" type="text" maxlength="32" autocomplete="off" placeholder="2–32 个字符"></label>
          <label class="field"><span class="field-label">显示名称</span><input id="nu-name" type="text" maxlength="40" placeholder="可选，默认同用户名"></label>
          <label class="field"><span class="field-label">初始密码</span><input id="nu-password" type="password" autocomplete="new-password" placeholder="至少 8 位"></label>
          <label class="field"><span class="field-label">角色</span>
            <select id="nu-role"><option value="user">普通成员</option><option value="admin">管理员</option></select>
          </label>
        </div>`,
      actions: [
        { label: '取消' },
        {
          label: '创建',
          kind: 'primary',
          onClick: async (wrap, close) => {
            const username = wrap.querySelector('#nu-username').value.trim();
            const name = wrap.querySelector('#nu-name').value.trim();
            const password = wrap.querySelector('#nu-password').value;
            const role = wrap.querySelector('#nu-role').value;
            if (!username || !password) { toast('请填写用户名和密码', { kind: 'warn' }); return false; }
            try {
              await api.post('/api/admin/users', { username, password, name, role });
              toast('用户已创建');
              close();
              if (current === 'users') render();
            } catch (err) {
              toast((err && err.message) || '创建失败', { kind: 'warn' });
              return false;
            }
          }
        }
      ]
    });
  }

  function openUserDrawer(u) {
    const isSelf = me && u.id === me.id;
    const body = `
      <dl class="kv">
        <dt>用户名</dt><dd>${esc(u.username)}</dd>
        <dt>创建时间</dt><dd>${esc(fmtDateTime(u.createdAt))}</dd>
        <dt>最近登录</dt><dd>${u.lastLoginAt ? esc(fmtDateTime(u.lastLoginAt)) : '从未登录'}</dd>
      </dl>
      <label class="field"><span class="field-label">显示名称</span><input id="usr-name" type="text" maxlength="40" value="${esc(u.name || '')}"></label>
      <label class="field"><span class="field-label">角色</span>
        <select id="usr-role">
          <option value="user"${u.role === 'user' ? ' selected' : ''}>普通成员</option>
          <option value="admin"${u.role === 'admin' ? ' selected' : ''}>管理员</option>
          ${u.role === 'guest' ? '<option value="guest" selected>访客（只读）</option>' : ''}
        </select>
      </label>
      <label class="check"><input id="usr-disabled" type="checkbox" ${u.disabled ? 'checked' : ''} ${isSelf ? 'disabled' : ''}><span>停用此账号（停用后立即退出所有登录）</span></label>
      ${isSelf ? `<div class="note">${icon('info')}<span>不能停用或删除当前登录的账号。</span></div>` : ''}`;
    openDrawer({
      title: '编辑用户 · ' + u.username,
      body,
      foot: `<button class="btn btn-ghost btn-sm" type="button" data-act="cancel">取消</button>
        <button class="btn btn-primary btn-sm" type="button" data-act="save">保存</button>`,
      onMount(el) {
        el.querySelector('[data-act="cancel"]').addEventListener('click', closeDrawer);
        el.querySelector('[data-act="save"]').addEventListener('click', async (ev) => {
          const btn = ev.currentTarget;
          btn.disabled = true;
          try {
            await api.patch('/api/admin/users/' + u.id, {
              name: el.querySelector('#usr-name').value.trim(),
              role: el.querySelector('#usr-role').value,
              disabled: el.querySelector('#usr-disabled').checked
            });
            toast('用户已保存');
            closeDrawer();
            if (current === 'users') render();
          } catch (err) {
            btn.disabled = false;
            toast((err && err.message) || '保存失败', { kind: 'warn' });
          }
        });
      }
    });
  }

  /* ================= 播放诊断 ================= */

  function fmtMs(v) {
    const n = Number(v);
    if (!n || !isFinite(n)) return '—';
    if (n >= 1000) return (n / 1000).toFixed(2) + ' s';
    return Math.round(n) + ' ms';
  }
  function fmtPct(v) {
    const n = Number(v);
    if (!n || !isFinite(n)) return '0%';
    return Math.round(n * 100) + '%';
  }
  const PREFETCH_LABEL = { idle: '空闲', loading: '预加载中', ready: '已预加载', skipped: '已跳过（需转码）', off: '已关闭', error: '预加载失败', cancelled: '已取消' };

  async function renderDiagnostics(r, my) {
    const d = await api.get('/api/admin/diagnostics');
    if (!isCurrent(my)) return;
    const events = d.events || [];
    const top = d.topTracks || [];
    const c = d.cache || {};
    const pb = d.playback || {};
    const up = pb.upstream || {};
    const cl = pb.client || {};
    const upRecent = up.recent || [];
    const reports = cl.reports || [];

    const eventRows = events.map((e) => `<tr>
        <td class="adm-mono">${esc(fmtDateTime(e.at))}</td>
        <td>${levelBadge(e.level)}</td>
        <td><span class="badge badge-mute">${esc(e.area)}</span></td>
        <td>${esc(e.message)}</td>
      </tr>`).join('');
    const topRows = top.map((t, i) => `<tr>
        <td class="num">${i + 1}</td>
        <td><div class="strong">${esc(t.title)}</div><div class="muted">${esc(t.artist || '未知歌手')}</div></td>
        <td class="num">${Number(t.plays) || 0}</td>
      </tr>`).join('');
    const reportRows = reports.map((x) => `<tr>
        <td class="adm-mono">${esc(fmtDateTime(x.at))}</td>
        <td><div class="strong">${esc(x.title || ('曲目 ' + (x.trackId || '')))}</div><div class="muted">${esc(x.source || '')} · ${esc((x.ext || '').toUpperCase())}${x.transcode ? ' · 转码' : ''}${x.prefetched ? ' · 预加载命中' : ''}</div></td>
        <td class="num">${x.failed ? '<span class="badge badge-warn">失败</span>' : esc(fmtMs(x.clickToPlayMs))}</td>
        <td class="num">${esc(fmtMs(x.metadataMs))}</td>
        <td class="num">${esc(fmtMs(x.bufferMs))}</td>
        <td>${esc(PREFETCH_LABEL[x.prefetchState] || x.prefetchState || '—')}</td>
        <td>${esc(x.failure || '—')}</td>
      </tr>`).join('');
    const upRows = upRecent.map((m) => `<tr>
        <td class="adm-mono">${esc(fmtDateTime(m.at))}</td>
        <td><span class="badge badge-mute">${esc(m.kind)}</span></td>
        <td>${esc(m.sourceType || '—')}</td>
        <td class="num">${m.status || '—'}</td>
        <td class="num">${esc(fmtMs(m.ttfbMs))}</td>
        <td class="num">${esc(fmtMs(m.totalMs))}</td>
        <td class="num">${m.reused ? '复用' : '新建'}${m.headCacheHit ? ' · 头部缓存' : ''}</td>
        <td>${esc(m.error || '—')}</td>
      </tr>`).join('');
    const lastFail = cl.lastFailure
      ? `${esc(cl.lastFailure.title || ('曲目 ' + cl.lastFailure.trackId))} · ${esc(cl.lastFailure.failure || '未知原因')}（${esc(fmtDateTime(cl.lastFailure.at))}）`
      : (Number(d.failedPlays) > 0 ? '查看下方异常事件' : '最近没有失败记录');
    const lastRep = cl.lastReport;
    const prefetchText = cl.count ? (PREFETCH_LABEL[cl.lastPrefetch] || cl.lastPrefetch || '—') : '—';

    view().innerHTML = `
      <div class="adm-cards">
        ${statCard('平均起播', esc(fmtMs(cl.avgClickMs)), `本地 ${esc(fmtMs(cl.avgLocalMs))} · WebDAV ${esc(fmtMs(cl.avgWebdavMs))}`, '')}
        ${statCard('连接复用率', esc(fmtPct(up.reuseRate)), `${Number(up.reused) || 0} / ${Number(up.requests) || 0} 次上游请求复用连接`, '')}
        ${statCard('上游平均 TTFB', esc(fmtMs(up.avgTtfbMs)), `头部缓存 ${Number(up.headCacheItems) || 0} 首 · ${esc(fmtBytes(up.headCacheBytes))}`, '')}
        ${statCard('下一首预加载', esc(prefetchText), cl.count ? `最近 ${Number(cl.count) || 0} 次切歌 · 成功率 ${esc(fmtPct(cl.successRate))}` : '还没有客户端耗时上报', '')}
      </div>
      <div class="panel">
        <div class="panel-head"><h2>播放耗时概览</h2><button class="btn btn-ghost btn-sm" type="button" data-act="refresh">${icon('refresh')}<span>刷新</span></button></div>
        <div class="adm-grid">
          <div>
            <dl class="kv">
              <dt>点击到开始播放</dt><dd>${esc(fmtMs(cl.avgClickMs))}${lastRep && !lastRep.failed ? '（最近 ' + esc(fmtMs(lastRep.clickToPlayMs)) + '）' : ''}</dd>
              <dt>本地 / WebDAV</dt><dd>${esc(fmtMs(cl.avgLocalMs))} / ${esc(fmtMs(cl.avgWebdavMs))}</dd>
              <dt>元数据就绪</dt><dd>${esc(fmtMs(cl.avgMetadataMs))}</dd>
              <dt>可播放（canplay）</dt><dd>${esc(fmtMs(cl.avgCanplayMs))}</dd>
              <dt>音频缓冲耗时</dt><dd>${esc(fmtMs(cl.avgBufferMs))}</dd>
              <dt>转码初始化</dt><dd>${esc(fmtMs(cl.avgTranscodeMs))}</dd>
            </dl>
          </div>
          <div>
            <dl class="kv">
              <dt>WebDAV 连接耗时</dt><dd>${upRecent.length ? esc(fmtMs(Math.max.apply(null, upRecent.map(m => Number(m.connectMs) || 0)))) + '（近期最大）' : '—'}</dd>
              <dt>上游响应耗时</dt><dd>${esc(fmtMs(up.avgTotalMs))}</dd>
              <dt>HTTP 首字节 TTFB</dt><dd>${esc(fmtMs(up.avgTtfbMs))}</dd>
              <dt>连接复用状态</dt><dd>${Number(up.reused) || 0} 次复用 / ${Number(up.requests) || 0} 次请求（${esc(fmtPct(up.reuseRate))}）</dd>
              <dt>头部缓存命中</dt><dd>${Number(up.headCacheHits) || 0} 次</dd>
              <dt>活跃音频流</dt><dd>${Number(up.activeStreams) || 0}</dd>
              <dt>最近切歌失败原因</dt><dd>${lastFail}</dd>
            </dl>
          </div>
        </div>
        <div class="note">${icon('info')}<span>连接复用率统计的是服务端到 WebDAV 的上游请求；客户端耗时由播放器在每次切歌后异步上报，未开启或尚未播放时显示「—」。</span></div>
      </div>
      <div class="panel">
        <div class="panel-head"><h2>最近切歌耗时（客户端）</h2></div>
        <div class="table-wrap">
          <table class="table">
            <thead><tr><th>时间</th><th>曲目</th><th class="num">起播</th><th class="num">元数据</th><th class="num">缓冲</th><th>预加载</th><th>失败原因</th></tr></thead>
            <tbody>${reportRows || '<tr><td colspan="7"><div class="empty empty-sm"><p>还没有客户端切歌耗时记录。</p></div></td></tr>'}</tbody>
          </table>
        </div>
      </div>
      <div class="panel">
        <div class="panel-head"><h2>最近上游请求与转码</h2></div>
        <div class="table-wrap">
          <table class="table">
            <thead><tr><th>时间</th><th>类型</th><th>曲源</th><th class="num">状态</th><th class="num">TTFB</th><th class="num">总耗时</th><th class="num">连接</th><th>错误</th></tr></thead>
            <tbody>${upRows || '<tr><td colspan="8"><div class="empty empty-sm"><p>还没有上游请求记录。</p></div></td></tr>'}</tbody>
          </table>
        </div>
      </div>
      <div class="panel">
        <div class="panel-head"><h2>播放异常事件</h2></div>
        <div class="table-wrap">
          <table class="table">
            <thead><tr><th>时间</th><th>级别</th><th>模块</th><th>详情</th></tr></thead>
            <tbody>${eventRows || '<tr><td colspan="4"><div class="empty empty-sm"><p>最近没有播放或转码异常。</p></div></td></tr>'}</tbody>
          </table>
        </div>
      </div>
      <div class="adm-grid">
        <div class="panel">
          <div class="panel-head"><h2>热门曲目</h2></div>
          <div class="table-wrap">
            <table class="table">
              <thead><tr><th class="num">#</th><th>曲目</th><th class="num">播放</th></tr></thead>
              <tbody>${topRows || '<tr><td colspan="3"><div class="empty empty-sm"><p>还没有播放记录。</p></div></td></tr>'}</tbody>
            </table>
          </div>
        </div>
        <div class="panel">
          <div class="panel-head"><h2>缓存状态</h2><a class="link" href="#/storage">存储管理</a></div>
          <dl class="kv">
            <dt>转码缓存</dt><dd>${Number(c.transcodeFiles) || 0} 个 · ${esc(fmtBytes(c.transcodeBytes))}</dd>
            <dt>封面缓存</dt><dd>${Number(c.coverFiles) || 0} 个 · ${esc(fmtBytes(c.coverBytes))}</dd>
            <dt>合计占用</dt><dd>${esc(fmtBytes(c.totalBytes))}</dd>
            <dt>缓存上限</dt><dd>${esc(fmtBytes(c.limitBytes))}</dd>
            <dt>磁盘剩余</dt><dd>${esc(fmtBytes(c.freeBytes))}</dd>
          </dl>
        </div>
      </div>`;
    bindClick(view(), '[data-act="refresh"]', () => render());
  }

  /* ================= 存储与缓存 ================= */

  async function renderStorage(r, my) {
    const [c, st] = await Promise.all([api.get('/api/admin/cache'), api.get('/api/admin/settings')]);
    if (!isCurrent(my)) return;
    const limit = Number(c.limitBytes) || 0;
    const used = Number(c.totalBytes) || 0;
    const pct = limit > 0 ? Math.min(100, Math.round((used / limit) * 100)) : 0;
    const trPct = limit > 0 ? Math.min(100, ((Number(c.transcodeBytes) || 0) / limit) * 100) : 0;
    const cvPct = limit > 0 ? Math.min(100, ((Number(c.coverBytes) || 0) / limit) * 100) : 0;

    view().innerHTML = `
      <div class="adm-cards">
        ${statCard('转码缓存', esc(fmtBytes(c.transcodeBytes)), `${Number(c.transcodeFiles) || 0} 个 MP3 缓存文件`)}
        ${statCard('封面缓存', esc(fmtBytes(c.coverBytes)), `${Number(c.coverFiles) || 0} 个封面文件`)}
        ${statCard('合计占用', esc(fmtBytes(used)), `上限 ${esc(fmtBytes(limit))}`, pct >= 90 ? 'stat-warn' : '')}
        ${statCard('磁盘剩余', esc(fmtBytes(c.freeBytes)), '缓存目录所在磁盘可用空间')}
      </div>
      <div class="panel">
        <div class="panel-head"><h2>缓存用量</h2><button class="btn btn-ghost btn-sm" type="button" data-act="refresh">${icon('refresh')}<span>刷新</span></button></div>
        <div class="meter" role="img" aria-label="缓存占用比例">
          <span class="meter-1" style="width:${trPct}%"></span>
          <span class="meter-2" style="width:${cvPct}%"></span>
        </div>
        <div class="legend">
          <span><i style="background:var(--accent)"></i>转码缓存 ${esc(fmtBytes(c.transcodeBytes))}</span>
          <span><i style="background:#FFB25E"></i>封面缓存 ${esc(fmtBytes(c.coverBytes))}</span>
          <span>已用 ${pct}% / 上限 ${esc(fmtBytes(limit))}</span>
        </div>
        <div class="adm-tools">
          <button class="btn btn-ghost btn-sm" type="button" data-act="clear-transcode">${icon('trash')}<span>清理转码缓存</span></button>
          <button class="btn btn-ghost btn-sm" type="button" data-act="clear-covers">${icon('trash')}<span>清理孤立封面</span></button>
          <button class="btn btn-danger-ghost btn-sm" type="button" data-act="clear-all">${icon('trash')}<span>清空全部缓存</span></button>
        </div>
        <div class="note">${icon('info')}<span>转码缓存用于按需转换浏览器不支持的格式（如 APE / WMA），超过上限时会自动淘汰最久未使用的文件。清理缓存不会影响曲库记录与原始音乐文件。缓存上限可在「设置」中调整（当前 ${Number(st.cacheLimitMB) || 0} MB）。</span></div>
      </div>`;

    bindClick(view(), '[data-act="refresh"]', () => render());
    const clear = async (scope, label) => {
      const ok = await confirm({ title: label, text: '将删除' + label.replace('清理', '').replace('清空', '') + '，不会影响曲库记录与原始音乐文件。', confirmLabel: '确认', danger: scope === 'all' });
      if (!ok) return;
      try {
        const res = await api.post('/api/admin/cache/clear', { scope });
        toast('已释放 ' + fmtBytes(res.freedBytes));
        render();
      } catch (err) {
        toast((err && err.message) || '清理失败', { kind: 'warn' });
      }
    };
    bindClick(view(), '[data-act="clear-transcode"]', () => clear('transcode', '清理转码缓存'));
    bindClick(view(), '[data-act="clear-covers"]', () => clear('covers', '清理孤立封面'));
    bindClick(view(), '[data-act="clear-all"]', () => clear('all', '清空全部缓存'));
  }

  /* ================= 备份与恢复 ================= */

  async function renderBackup(r, my) {
    const res = await api.get('/api/admin/backups');
    if (!isCurrent(my)) return;
    const items = res.items || [];
    const rows = items.map((b) => `<tr>
        <td><div class="strong adm-mono">${esc(b.name)}</div><div class="muted adm-mono">${esc((b.sha256 || '').slice(0, 16))}${b.sha256 ? '…' : ''}</div></td>
        <td>${esc(fmtDateTime(b.createdAt))}</td>
        <td class="num">${esc(fmtBytes(b.size))}</td>
        <td>${badge(b.label === 'manual' ? '手动' : b.label === 'scheduled' ? '定时' : b.label === 'pre-restore' ? '恢复前自动' : (b.label || '备份'), b.label === 'pre-restore' ? 'warn' : 'mute')}</td>
        <td><div class="row-actions">
          <a class="btn btn-ghost btn-sm" href="api/admin/backups/download?name=${encodeURIComponent(b.name)}" download>下载</a>
          <button class="btn btn-ghost btn-sm" type="button" data-act="restore" data-name="${esc(b.name)}">恢复</button>
          <button class="btn btn-danger-ghost btn-sm" type="button" data-act="delete" data-name="${esc(b.name)}">删除</button>
        </div></td>
      </tr>`).join('');

    view().innerHTML = `
      <div class="panel">
        <div class="adm-bar">
          <div class="adm-tools">
            <span class="badge badge-mute">共 ${items.length} 个备份</span>
            <span class="badge badge-mute">自动保留最近 ${Number(res.keep) || 0} 份</span>
            <span class="badge badge-mute">${Number(res.intervalHours) > 0 ? '每 ' + Number(res.intervalHours) + ' 小时自动备份' : '未开启定时备份'}</span>
          </div>
          <div class="adm-tools">
            <button class="btn btn-ghost btn-sm" type="button" data-act="refresh">${icon('refresh')}<span>刷新</span></button>
            <button class="btn btn-primary btn-sm" type="button" data-act="create">${icon('archive')}<span>立即备份</span></button>
          </div>
        </div>
        <div class="table-wrap">
          <table class="table">
            <thead><tr><th>文件名 / SHA-256</th><th>创建时间</th><th class="num">大小</th><th>类型</th><th style="text-align:right">操作</th></tr></thead>
            <tbody>${rows || '<tr><td colspan="5"><div class="empty empty-sm"><h2>还没有备份</h2><p>点击「立即备份」创建第一份数据库快照，包含用户、曲库、歌单、设置与加密密钥。</p></div></td></tr>'}</tbody>
          </table>
        </div>
        <div class="note note-warn">${icon('info')}<span>恢复备份会覆盖当前数据库中的用户、曲源、曲库、歌单、播放记录与系统设置（恢复前会自动生成一份「恢复前自动」备份）。恢复后当前登录可能失效，需要重新登录。定时备份间隔与保留数量可在「设置」中调整。</span></div>
      </div>`;

    bindClick(view(), '[data-act="refresh"]', () => render());
    bindClick(view(), '[data-act="create"]', async (el) => {
      el.disabled = true;
      try {
        const f = await api.post('/api/admin/backups');
        toast('已创建备份：' + f.name);
        render();
      } catch (err) {
        el.disabled = false;
        toast((err && err.message) || '备份失败', { kind: 'warn' });
      }
    });
    bindClick(view(), '[data-act="restore"]', async (el) => {
      const name = el.dataset.name;
      const ok = await confirm({
        title: '恢复备份',
        text: '将使用备份「' + name + '」覆盖当前数据库。恢复前会自动保存一份当前数据的备份，但恢复后新产生的数据（如新扫描的曲目、新歌单）会丢失。确定继续？',
        confirmLabel: '恢复并覆盖',
        danger: true
      });
      if (!ok) return;
      el.disabled = true;
      try {
        await api.post('/api/admin/backups/restore', { name });
        toast('已恢复备份，正在重新加载…');
        setTimeout(() => location.reload(), 900);
      } catch (err) {
        el.disabled = false;
        toast((err && err.message) || '恢复失败', { kind: 'warn' });
      }
    });
    bindClick(view(), '[data-act="delete"]', async (el) => {
      const name = el.dataset.name;
      const ok = await confirm({ title: '删除备份', text: '将永久删除备份文件「' + name + '」，无法恢复。', confirmLabel: '删除', danger: true });
      if (!ok) return;
      try {
        await api.post('/api/admin/backups/delete', { name });
        toast('已删除备份');
        render();
      } catch (err) {
        toast((err && err.message) || '删除失败', { kind: 'warn' });
      }
    });
  }

  /* ================= 系统设置 ================= */

  async function renderSettings(r, my) {
    const st = await api.get('/api/admin/settings');
    if (!isCurrent(my)) return;
    const bitrates = ['128k', '192k', '256k', '320k'];
    view().innerHTML = `
      <form class="panel" id="adm-settings">
        <div class="panel-head"><h2>站点与曲库</h2></div>
        <div class="form-grid">
          <label class="field"><span class="field-label">站点名称</span><input id="set-sitename" type="text" maxlength="40" value="${esc(st.siteName || '')}"></label>
          <label class="field"><span class="field-label">站点描述</span><input id="set-sitedesc" type="text" maxlength="120" value="${esc(st.siteDescription || '')}"></label>
          <label class="field"><span class="field-label">默认主题</span>
            <select id="set-theme">
              <option value="system"${st.defaultTheme === 'system' ? ' selected' : ''}>跟随系统</option>
              <option value="dark"${st.defaultTheme === 'dark' ? ' selected' : ''}>深色</option>
              <option value="light"${st.defaultTheme === 'light' ? ' selected' : ''}>浅色</option>
            </select>
          </label>
          <label class="field"><span class="field-label">默认音质策略</span>
            <select id="set-quality">
              <option value="auto"${st.defaultQuality === 'auto' ? ' selected' : ''}>自动（不支持时转码）</option>
              <option value="original"${st.defaultQuality === 'original' ? ' selected' : ''}>原始音质（不转码）</option>
              <option value="compatible"${st.defaultQuality === 'compatible' ? ' selected' : ''}>兼容优先（统一 MP3）</option>
            </select>
          </label>
          <label class="field"><span class="field-label">定时扫描间隔（分钟，0 关闭）</span><input id="set-scan" type="number" min="0" max="10080" value="${Number(st.scanIntervalMinutes) || 0}"></label>
          <div class="field"><span class="field-label">访问选项</span>
            <div class="checks">
              <label class="check"><input id="set-guest" type="checkbox" ${st.guestAccess ? 'checked' : ''}><span>允许访客只读访问</span></label>
            </div>
          </div>
        </div>

        <div class="panel-head"><h2>播放与转码</h2></div>
        <div class="form-grid">
          <label class="field"><span class="field-label">转码码率</span>
            <select id="set-bitrate">
              ${bitrates.map((b) => `<option value="${b}"${st.transcodeBitrate === b ? ' selected' : ''}>${b}</option>`).join('')}
              ${bitrates.indexOf(st.transcodeBitrate) < 0 ? `<option value="${esc(st.transcodeBitrate || '192k')}" selected>${esc(st.transcodeBitrate || '192k')}</option>` : ''}
            </select>
          </label>
          <label class="field"><span class="field-label">转码并发数（1–4）</span><input id="set-concurrency" type="number" min="1" max="4" value="${Number(st.transcodeConcurrency) || 1}"></label>
          <label class="field"><span class="field-label">缓存上限（MB）</span><input id="set-cache" type="number" min="0" max="1048576" value="${Number(st.cacheLimitMB) || 0}"></label>
          <div class="field"><span class="field-label">下一首预加载</span>
            <div class="checks">
              <label class="check"><input id="set-prefetch" type="checkbox" ${st.prefetchEnabled !== false ? 'checked' : ''}><span>允许播放器在当前歌曲稳定后预加载下一首（仅预暖连接与少量头部数据）</span></label>
            </div>
          </div>
        </div>

        <div class="panel-head"><h2>备份</h2></div>
        <div class="form-grid">
          <label class="field"><span class="field-label">定时备份间隔（小时，0 关闭）</span><input id="set-backup-hours" type="number" min="0" max="8760" value="${Number(st.backupIntervalHours) || 0}"></label>
          <label class="field"><span class="field-label">保留备份数量</span><input id="set-backup-keep" type="number" min="1" max="100" value="${Number(st.backupKeep) || 10}"></label>
        </div>

        <div class="adm-tools">
          <button class="btn btn-primary btn-sm" type="submit">${icon('check')}<span>保存设置</span></button>
          <button class="btn btn-ghost btn-sm" type="button" data-act="reload">重新读取</button>
        </div>
        <div class="note">${icon('info')}<span>定时扫描与定时备份由后台调度器每分钟检查一次；修改后立即生效，无需重启容器。环境变量 <span class="adm-mono">YM_TRANSCODE_BITRATE</span>、<span class="adm-mono">YM_CACHE_LIMIT_MB</span>、<span class="adm-mono">YM_MAX_TRANSCODES</span> 存在时会优先生效。</span></div>
      </form>

      <form class="panel" id="adm-password">
        <div class="panel-head"><h2>修改我的密码</h2></div>
        <div class="form-grid">
          <label class="field"><span class="field-label">当前密码</span><input id="pw-old" type="password" autocomplete="current-password"></label>
          <span></span>
          <label class="field"><span class="field-label">新密码（至少 8 位）</span><input id="pw-new" type="password" autocomplete="new-password"></label>
          <label class="field"><span class="field-label">确认新密码</span><input id="pw-new2" type="password" autocomplete="new-password"></label>
        </div>
        <div class="adm-tools"><button class="btn btn-primary btn-sm" type="submit">${icon('lock')}<span>更新密码</span></button></div>
        <div class="note">${icon('info')}<span>修改密码后，除当前设备外的其他登录会话会立即失效。</span></div>
      </form>`;

    const form = view().querySelector('#adm-settings');
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = form.querySelector('button[type="submit"]');
      btn.disabled = true;
      const payload = {
        siteName: view().querySelector('#set-sitename').value.trim(),
        siteDescription: view().querySelector('#set-sitedesc').value.trim(),
        defaultTheme: view().querySelector('#set-theme').value,
        defaultQuality: view().querySelector('#set-quality').value,
        guestAccess: view().querySelector('#set-guest').checked,
        registrationEnabled: !!st.registrationEnabled,
        scanIntervalMinutes: Math.max(0, parseInt(view().querySelector('#set-scan').value, 10) || 0),
        transcodeBitrate: view().querySelector('#set-bitrate').value,
        transcodeConcurrency: Math.max(1, Math.min(4, parseInt(view().querySelector('#set-concurrency').value, 10) || 1)),
        cacheLimitMB: Math.max(0, parseInt(view().querySelector('#set-cache').value, 10) || 0),
        prefetchEnabled: view().querySelector('#set-prefetch').checked,
        backupIntervalHours: Math.max(0, parseInt(view().querySelector('#set-backup-hours').value, 10) || 0),
        backupKeep: Math.max(1, parseInt(view().querySelector('#set-backup-keep').value, 10) || 10)
      };
      try {
        await api.put('/api/admin/settings', payload);
        site = Object.assign({}, site, { siteName: payload.siteName, siteDescription: payload.siteDescription });
        updateSub();
        toast('设置已保存');
      } catch (err) {
        toast((err && err.message) || '保存失败', { kind: 'warn' });
      }
      btn.disabled = false;
    });
    bindClick(view(), '[data-act="reload"]', () => render());

    const pwForm = view().querySelector('#adm-password');
    pwForm.addEventListener('submit', async (e) => {
      e.preventDefault();
      const oldPassword = view().querySelector('#pw-old').value;
      const newPassword = view().querySelector('#pw-new').value;
      const again = view().querySelector('#pw-new2').value;
      if (!oldPassword || !newPassword) { toast('请填写当前密码和新密码', { kind: 'warn' }); return; }
      if (newPassword.length < 8) { toast('新密码至少 8 位', { kind: 'warn' }); return; }
      if (newPassword !== again) { toast('两次输入的新密码不一致', { kind: 'warn' }); return; }
      const btn = pwForm.querySelector('button[type="submit"]');
      btn.disabled = true;
      try {
        await api.post('/api/auth/password', { oldPassword, newPassword });
        toast('密码已更新');
        pwForm.reset();
      } catch (err) {
        toast((err && err.message) || '修改密码失败', { kind: 'warn' });
      }
      btn.disabled = false;
    });
  }

  /* ================= 日志 ================= */

  async function renderLogs(r, my) {
    const level = r.params.level || '';
    const area = r.params.area || '';
    const qs = new URLSearchParams();
    if (level) qs.set('level', level);
    if (area) qs.set('area', area);
    qs.set('limit', '200');
    const res = await api.get('/api/admin/logs?' + qs.toString());
    if (!isCurrent(my)) return;
    const items = res.items || [];
    const areas = ['auth', 'scan', 'stream', 'transcode', 'source', 'cache', 'backup', 'settings', 'user', 'library', 'system'];
    const rows = items.map((l) => `<tr>
        <td class="adm-mono">${esc(fmtDateTime(l.at))}</td>
        <td>${levelBadge(l.level)}</td>
        <td><span class="badge badge-mute">${esc(l.area)}</span></td>
        <td>${esc(l.message)}</td>
      </tr>`).join('');

    view().innerHTML = `
      <div class="panel">
        <div class="adm-bar">
          <form class="adm-search" id="log-filter">
            <select name="level" class="adm-select" aria-label="级别">
              <option value="">全部级别</option>
              <option value="info"${level === 'info' ? ' selected' : ''}>信息</option>
              <option value="warn"${level === 'warn' ? ' selected' : ''}>警告</option>
              <option value="error"${level === 'error' ? ' selected' : ''}>错误</option>
            </select>
            <select name="area" class="adm-select" aria-label="模块">
              <option value="">全部模块</option>
              ${areas.map((a) => `<option value="${a}"${area === a ? ' selected' : ''}>${a}</option>`).join('')}
            </select>
            <button class="btn btn-primary btn-sm" type="submit">筛选</button>
          </form>
          <div class="adm-tools">
            <span class="badge badge-mute">最近 ${items.length} 条</span>
            <button class="btn btn-ghost btn-sm" type="button" data-act="refresh">${icon('refresh')}<span>刷新</span></button>
          </div>
        </div>
        <div class="table-wrap">
          <table class="table">
            <thead><tr><th>时间</th><th>级别</th><th>模块</th><th>内容</th></tr></thead>
            <tbody>${rows || '<tr><td colspan="4"><div class="empty empty-sm"><p>没有符合条件的日志。</p></div></td></tr>'}</tbody>
          </table>
        </div>
        <div class="note">${icon('info')}<span>系统仅保留最近 1000 条日志，超出后自动清理最旧记录。播放与转码失败会记录在 stream / transcode 模块。</span></div>
      </div>`;

    const form = view().querySelector('#log-filter');
    form.addEventListener('submit', (e) => {
      e.preventDefault();
      const fd = new FormData(form);
      const params = new URLSearchParams();
      const lv = String(fd.get('level') || '');
      const ar = String(fd.get('area') || '');
      if (lv) params.set('level', lv);
      if (ar) params.set('area', ar);
      const s = params.toString();
      go('#/logs' + (s ? '?' + s : ''));
    });
    bindClick(view(), '[data-act="refresh"]', () => render());
  }

  /* ================= 外壳与启动 ================= */

  function updateSub() {
    const el = document.getElementById('adm-sub');
    if (el) el.textContent = (site.siteName || '宇见音乐') + ' · ' + (version || '3.0.0-alpha.3') + ' · 仅站主可见';
  }

  function applyThemeBtn() {
    const btn = document.querySelector('[data-act="theme"]');
    if (!btn) return;
    const dark = document.documentElement.dataset.theme !== 'light';
    btn.innerHTML = icon(dark ? 'moon' : 'sun');
    btn.setAttribute('aria-label', '切换明暗');
  }

  function bindGlobal() {
    window.addEventListener('hashchange', () => { if (me && me.role === 'admin') render(); });
    window.addEventListener('ym:unauthorized', () => { if (!loggingIn) showLogin(); });
    document.addEventListener('keydown', (e) => {
      if (e.key !== 'Escape') return;
      const layer = document.getElementById('layer');
      if (layer && !layer.hidden) return;
      if (drawerOpen) closeDrawer();
    });
    const themeBtn = document.querySelector('[data-act="theme"]');
    if (themeBtn) {
      themeBtn.addEventListener('click', () => {
        const dark = document.documentElement.dataset.theme !== 'light';
        const next = dark ? 'light' : 'dark';
        document.documentElement.dataset.theme = next;
        try { localStorage.setItem('yumusic.v3.admin.theme', next); } catch (e) { }
        applyThemeBtn();
      });
    }
  }

  async function boot() {
    bindGlobal();
    applyThemeBtn();
    try {
      const res = await api.get('/api/auth/me');
      me = res.user || null;
      version = res.version || '';
      if (!me) { showLogin(); return; }
      if (me.role !== 'admin') { showDenied(); return; }
      try {
        const pub = await api.get('/api/public/site');
        if (pub && pub.settings) site = pub.settings;
        if (pub && pub.version && !version) version = pub.version;
      } catch (e) { /* 使用默认站点名 */ }
      const nameEl = document.getElementById('adm-user-name');
      if (nameEl) nameEl.textContent = me.name || me.username;
      updateSub();
      await render();
    } catch (err) {
      if (err && (err.status === 401 || err.code === 'unauthorized')) { showLogin(); return; }
      view().innerHTML = errorPanel(err);
      const retry = view().querySelector('[data-act="retry"]');
      if (retry) retry.addEventListener('click', () => location.reload());
    }
  }

  return { boot, render, get user() { return me; } };
})();

document.addEventListener('DOMContentLoaded', () => { YM.admin.boot(); });
