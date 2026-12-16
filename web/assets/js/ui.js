/* YuMusic 3.0 — 基础 UI 工具：图标、格式化、提示、弹层 */
window.YM = window.YM || {};

YM.ui = (function () {
  const esc = (s) => String(s == null ? '' : s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

  const P = {
    play: '<path d="M8 5.2v13.6a1 1 0 0 0 1.53.85l11.1-6.8a1 1 0 0 0 0-1.7L9.53 4.35A1 1 0 0 0 8 5.2z" fill="currentColor" stroke="none"/>',
    pause: '<rect x="7" y="5" width="3.6" height="14" rx="1.3" fill="currentColor" stroke="none"/><rect x="13.4" y="5" width="3.6" height="14" rx="1.3" fill="currentColor" stroke="none"/>',
    prev: '<rect x="5" y="5" width="2.2" height="14" rx="1.1" fill="currentColor" stroke="none"/><path d="M19 6.2v11.6a.9.9 0 0 1-1.4.75L8.9 12.75a.9.9 0 0 1 0-1.5l8.7-5.8A.9.9 0 0 1 19 6.2z" fill="currentColor" stroke="none"/>',
    next: '<rect x="16.8" y="5" width="2.2" height="14" rx="1.1" fill="currentColor" stroke="none"/><path d="M5 6.2v11.6a.9.9 0 0 0 1.4.75l8.7-5.8a.9.9 0 0 0 0-1.5L6.4 5.45A.9.9 0 0 0 5 6.2z" fill="currentColor" stroke="none"/>',
    heart: '<path d="M20.3 5.1a5.2 5.2 0 0 0-7.4 0L12 6l-.9-.9a5.2 5.2 0 1 0-7.4 7.4l.9.9L12 20.8l7.4-7.4.9-.9a5.2 5.2 0 0 0 0-7.4z"/>',
    heartFill: '<path d="M20.3 5.1a5.2 5.2 0 0 0-7.4 0L12 6l-.9-.9a5.2 5.2 0 1 0-7.4 7.4l.9.9L12 20.8l7.4-7.4.9-.9a5.2 5.2 0 0 0 0-7.4z" fill="currentColor" stroke="none"/>',
    shuffle: '<path d="M16 4h4v4M4 20 20 4M20 16v4h-4M4 4l4.5 4.5M14.5 14.5 20 20"/>',
    info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5.2M12 7.8v.4"/>',
    archive: '<rect x="3.5" y="4.5" width="17" height="4.5" rx="1.5"/><path d="M5 9v9.5A1.5 1.5 0 0 0 6.5 20h11A1.5 1.5 0 0 0 19 18.5V9M10 13h4"/>',
    music: '<path d="M9 18V6.5l10-2v11"/><circle cx="6.5" cy="18" r="2.5"/><circle cx="16.5" cy="15.5" r="2.5"/>',
    repeat: '<path d="m17 2 4 4-4 4M3 11v-1a4 4 0 0 1 4-4h14M7 22l-4-4 4-4M21 13v1a4 4 0 0 1-4 4H3"/>',
    repeat1: '<path d="m17 2 4 4-4 4M3 11v-1a4 4 0 0 1 4-4h14M7 22l-4-4 4-4M21 13v1a4 4 0 0 1-4 4H3M11 10h1.2v4"/>',
    lyrics: '<path d="M4 7h16M4 12h13M4 17h9"/><path d="M19.5 14.5v5.2" opacity="0"/>',
    queue: '<path d="M4 7h12M4 12h12M4 17h7"/><path d="M15.5 14.2v5.2l4.2-2.6z" fill="currentColor" stroke="none"/>',
    volume: '<path d="M4 9.6h3L11 6.2v11.6l-4-3.4H4z"/><path d="M15 9.3a3.8 3.8 0 0 1 0 5.4M17.8 6.8a7.4 7.4 0 0 1 0 10.4"/>',
    volumeX: '<path d="M4 9.6h3L11 6.2v11.6l-4-3.4H4z"/><path d="m15.5 9.5 5 5M20.5 9.5l-5 5"/>',
    expand: '<path d="M8.5 3.5H5.5a2 2 0 0 0-2 2v3M15.5 3.5h3a2 2 0 0 1 2 2v3M20.5 15.5v3a2 2 0 0 1-2 2h-3M3.5 15.5v3a2 2 0 0 0 2 2h3"/>',
    collapse: '<path d="m6 9.5 6 6 6-6"/>',
    chevronRight: '<path d="m9.5 6 6 6-6 6"/>',
    chevronLeft: '<path d="m14.5 6-6 6 6 6"/>',
    search: '<circle cx="11" cy="11" r="6.6"/><path d="m20 20-3.7-3.7"/>',
    home: '<path d="M3.5 10.6 12 3.9l8.5 6.7"/><path d="M5.6 9.6V20h12.8V9.6"/><path d="M9.8 20v-5.2h4.4V20"/>',
    library: '<rect x="3.6" y="4" width="4" height="16" rx="1.2"/><rect x="9.6" y="4" width="4" height="16" rx="1.2"/><path d="m15.6 5.5 3.8-.9 3 14.6-3.8.9z"/>',
    clock: '<circle cx="12" cy="12" r="8.4"/><path d="M12 7.6V12l3.1 2"/>',
    plus: '<path d="M12 5.2v13.6M5.2 12h13.6"/>',
    settings: '<path d="M6 4v5.6M6 14.4V20M12 4v9.6M12 18.4V20M18 4v2.4M18 11.2V20"/><circle cx="6" cy="12" r="2.2"/><circle cx="12" cy="16" r="2.2"/><circle cx="18" cy="8.8" r="2.2"/>',
    more: '<circle cx="5" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="19" cy="12" r="1.6" fill="currentColor" stroke="none"/>',
    x: '<path d="m6 6 12 12M18 6 6 18"/>',
    check: '<path d="m5 12.6 4.6 4.6L19 7.4"/>',
    trash: '<path d="M4 7h16M9.6 7V4.8h4.8V7M6.4 7l.9 12.2a1.5 1.5 0 0 0 1.5 1.3h6.4a1.5 1.5 0 0 0 1.5-1.3L17.6 7"/><path d="M10.2 11v6M13.8 11v6"/>',
    grip: '<circle cx="9" cy="7" r="1.3" fill="currentColor" stroke="none"/><circle cx="15" cy="7" r="1.3" fill="currentColor" stroke="none"/><circle cx="9" cy="12" r="1.3" fill="currentColor" stroke="none"/><circle cx="15" cy="12" r="1.3" fill="currentColor" stroke="none"/><circle cx="9" cy="17" r="1.3" fill="currentColor" stroke="none"/><circle cx="15" cy="17" r="1.3" fill="currentColor" stroke="none"/>',
    folder: '<path d="M3.6 7.4A1.6 1.6 0 0 1 5.2 6h3.9l2 2.2h7.7a1.6 1.6 0 0 1 1.6 1.6v8.8a1.6 1.6 0 0 1-1.6 1.6H5.2a1.6 1.6 0 0 1-1.6-1.6z"/>',
    user: '<circle cx="12" cy="8" r="4"/><path d="M4.6 20a7.4 7.4 0 0 1 14.8 0"/>',
    moon: '<path d="M20 14.6A8.6 8.6 0 0 1 9.4 4 7 7 0 1 0 20 14.6z"/>',
    sun: '<circle cx="12" cy="12" r="4.2"/><path d="M12 2.6v2.2M12 19.2v2.2M2.6 12h2.2M19.2 12h2.2M5.4 5.4l1.6 1.6M17 17l1.6 1.6M18.6 5.4 17 7M7 17l-1.6 1.6"/>',
    monitor: '<rect x="3" y="4.5" width="18" height="12" rx="2.2"/><path d="M8 20h8M12 16.5V20"/>',
    alert: '<path d="M12 4.2 3.2 19.4h17.6z"/><path d="M12 9.6v4.6M12 17.1v.3"/>',
    refresh: '<path d="M20 12a8 8 0 1 1-2.5-5.8"/><path d="M20 4.2v5h-5"/>',
    arrowLeft: '<path d="M19 12H5M11 6l-6 6 6 6"/>',
    edit: '<path d="M4 20h4.2L18.7 9.5a2 2 0 0 0-2.8-2.8L5.4 17.2z"/><path d="m14.4 6.7 2.9 2.9"/>',
    image: '<rect x="3.5" y="4.5" width="17" height="15" rx="2.6"/><circle cx="9" cy="10" r="1.6"/><path d="m4.6 17.2 4.6-4.3 3.9 3.5 2.6-2.3 4.4 3.9"/>',
    download: '<path d="M12 4v10.4M8 10.6l4 4 4-4M5 19.4h14"/>',
    drive: '<rect x="3" y="7" width="18" height="10" rx="2.4"/><path d="M6.8 12h2M15.2 12h2"/>',
    database: '<ellipse cx="12" cy="6.4" rx="7.4" ry="3"/><path d="M4.6 6.4v11.2c0 1.7 3.3 3 7.4 3s7.4-1.3 7.4-3V6.4"/><path d="M4.6 12c0 1.7 3.3 3 7.4 3s7.4-1.3 7.4-3"/>',
    activity: '<path d="M3 12h3.8l2.5-6.4 5 12.8L16.8 12H21"/>',
    shield: '<path d="M12 3.4 5.2 5.9v6c0 4.1 2.9 7.4 6.8 8.7 3.9-1.3 6.8-4.6 6.8-8.7v-6z"/>',
    playlistPlus: '<path d="M3 6h11M3 11h11M3 16h7"/><path d="M17 13.4v5.8M14.1 16.3h5.8"/>',
    logout: '<path d="M14 4.4h4.2a2 2 0 0 1 2 2v11.2a2 2 0 0 1-2 2H14"/><path d="M10 8.2 6 12l4 3.8M6 12h9"/>',
    sort: '<path d="M8 4.4v15.2M4.6 8 8 4.4 11.4 8M16 19.6V4.4M12.6 16 16 19.6 19.4 16"/>',
    swap: '<path d="M4 8.5h13a3.5 3.5 0 0 1 0 7h-1.4"/><path d="M7.4 5 4 8.5 7.4 12M20 15.5h-13a3.5 3.5 0 0 1 0-7h1.4"/>',
    lock: '<rect x="5" y="10.4" width="14" height="9.6" rx="2.6"/><path d="M8.6 10.4V8a3.4 3.4 0 0 1 6.8 0v2.4"/>',
    wifi: '<path d="M4 9.4a12 12 0 0 1 16 0M7 12.8a7.6 7.6 0 0 1 10 0M10 16.2a3.2 3.2 0 0 1 4 0"/><circle cx="12" cy="19.4" r="1" fill="currentColor" stroke="none"/>',
    wifiOff: '<path d="M4 9.4a12 12 0 0 1 5-2.8M15 6.7a12 12 0 0 1 5 2.7M7 12.8a7.6 7.6 0 0 1 3-1.9M14 11a7.6 7.6 0 0 1 3 1.8M10 16.2a3.2 3.2 0 0 1 4 0"/><path d="m4 4 16 16"/>'
  };

  function icon(name, cls) {
    const body = P[name] || P.play;
    return `<svg class="ic${cls ? ' ' + cls : ''}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">${body}</svg>`;
  }

  function fmtTime(sec) {
    if (sec == null || isNaN(sec)) return '0:00';
    sec = Math.max(0, Math.floor(sec));
    const m = Math.floor(sec / 60), s = sec % 60;
    return m + ':' + String(s).padStart(2, '0');
  }
  function fmtTotal(sec) {
    const m = Math.round(sec / 60);
    if (m < 60) return m + ' 分钟';
    return Math.floor(m / 60) + ' 小时 ' + (m % 60) + ' 分钟';
  }
  function fmtCount(n) { return n + ' 首'; }
  function fmtRel(ts) {
    const d = Date.now() - ts;
    if (d < 60e3) return '刚刚';
    if (d < 3600e3) return Math.floor(d / 60e3) + ' 分钟前';
    if (d < 86400e3) return Math.floor(d / 3600e3) + ' 小时前';
    if (d < 86400e3 * 2) return '昨天';
    if (d < 86400e3 * 30) return Math.floor(d / 86400e3) + ' 天前';
    const dt = new Date(ts);
    return (dt.getMonth() + 1) + ' 月 ' + dt.getDate() + ' 日';
  }
  function fmtDay(ts) {
    const dt = new Date(ts), now = new Date();
    const sameDay = dt.toDateString() === now.toDateString();
    const hm = String(dt.getHours()).padStart(2, '0') + ':' + String(dt.getMinutes()).padStart(2, '0');
    if (sameDay) return '今天 ' + hm;
    const y = new Date(now.getTime() - 86400e3);
    if (dt.toDateString() === y.toDateString()) return '昨天 ' + hm;
    return (dt.getMonth() + 1) + ' 月 ' + dt.getDate() + ' 日';
  }

  /* ---------- 提示条 ---------- */
  function toast(msg, opts) {
    opts = opts || {};
    const root = document.getElementById('toasts');
    const el = document.createElement('div');
    el.className = 'toast' + (opts.kind ? ' toast-' + opts.kind : '');
    el.setAttribute('role', 'status');
    el.innerHTML = `<span class="toast-msg">${esc(msg)}</span>` + (opts.action ? `<button class="toast-act" type="button">${esc(opts.action.label)}</button>` : '');
    root.appendChild(el);
    requestAnimationFrame(() => el.classList.add('in'));
    let t = setTimeout(close, opts.duration || 2800);
    function close() {
      clearTimeout(t);
      el.classList.remove('in');
      setTimeout(() => el.remove(), 220);
    }
    if (opts.action) {
      el.querySelector('.toast-act').addEventListener('click', () => { close(); opts.action.onClick(); });
    }
    return close;
  }

  /* ---------- 弹层 ---------- */
  let layerStack = [];
  function lockScroll(on) { document.documentElement.classList.toggle('no-scroll', on); }

  function modal(opts) {
    const layer = document.getElementById('layer');
    const prevFocus = document.activeElement;
    const wrap = document.createElement('div');
    wrap.className = 'overlay' + (opts.sheet ? ' overlay-sheet' : '');
    wrap.innerHTML = `<div class="modal${opts.size ? ' modal-' + opts.size : ''}" role="dialog" aria-modal="true" aria-label="${esc(opts.title || '对话框')}">
        <div class="modal-head">
          <h2 class="modal-title">${esc(opts.title || '')}</h2>
          <button class="icon-btn" type="button" data-close aria-label="关闭">${icon('x')}</button>
        </div>
        <div class="modal-body">${opts.html || ''}</div>
        ${opts.actions && opts.actions.length ? `<div class="modal-foot">${opts.actions.map((a, i) => `<button class="btn ${a.kind === 'primary' ? 'btn-primary' : a.kind === 'danger' ? 'btn-danger' : 'btn-ghost'}" type="button" data-i="${i}">${esc(a.label)}</button>`).join('')}</div>` : ''}
      </div>`;
    layer.appendChild(wrap);
    layer.hidden = false;
    lockScroll(true);
    layerStack.push(wrap);

    function close() {
      wrap.classList.remove('in');
      setTimeout(() => wrap.remove(), 180);
      layerStack = layerStack.filter(x => x !== wrap);
      if (!layerStack.length) { layer.hidden = true; lockScroll(false); }
      document.removeEventListener('keydown', onKey);
      if (prevFocus && prevFocus.focus) prevFocus.focus();
      if (opts.onClose) opts.onClose();
    }
    function onKey(e) { if (e.key === 'Escape') { e.stopPropagation(); close(); } }
    document.addEventListener('keydown', onKey);
    wrap.addEventListener('mousedown', (e) => { if (e.target === wrap) close(); });
    wrap.querySelector('[data-close]').addEventListener('click', close);
    wrap.querySelectorAll('[data-i]').forEach(b => {
      b.addEventListener('click', () => {
        const a = opts.actions[Number(b.dataset.i)];
        const r = a.onClick ? a.onClick(wrap, close) : undefined;
        if (r !== false && a.autoClose !== false) close();
      });
    });
    requestAnimationFrame(() => wrap.classList.add('in'));
    if (opts.onMount) opts.onMount(wrap, close);
    const focusEl = wrap.querySelector('[autofocus], input, textarea, .btn-primary, button');
    if (focusEl) setTimeout(() => focusEl.focus(), 40);
    return { el: wrap, close };
  }

  function confirm(opts) {
    return new Promise((resolve) => {
      let done = false;
      modal({
        title: opts.title || '确认操作',
        html: `<p class="modal-text">${esc(opts.text || '')}</p>`,
        size: 'sm',
        actions: [
          { label: opts.cancelLabel || '取消', onClick: () => { done = true; resolve(false); } },
          { label: opts.confirmLabel || '确认', kind: opts.danger ? 'danger' : 'primary', onClick: () => { done = true; resolve(true); } }
        ],
        onClose: () => { if (!done) resolve(false); }
      });
    });
  }

  /* ---------- 浮动菜单 ---------- */
  let openMenu = null;
  function closeMenu() {
    if (!openMenu) return;
    openMenu.el.remove();
    document.removeEventListener('mousedown', openMenu.onDown, true);
    document.removeEventListener('keydown', openMenu.onKey, true);
    window.removeEventListener('resize', closeMenu);
    openMenu = null;
  }
  function menu(anchor, items, opts) {
    opts = opts || {};
    closeMenu();
    const el = document.createElement('div');
    el.className = 'menu' + (opts.className ? ' ' + opts.className : '');
    el.setAttribute('role', 'menu');
    el.innerHTML = items.map((it, i) => {
      if (it.separator) return '<div class="menu-sep"></div>';
      if (it.heading) return `<div class="menu-heading">${esc(it.heading)}</div>`;
      return `<button class="menu-item${it.danger ? ' danger' : ''}" type="button" role="menuitem" data-i="${i}" ${it.disabled ? 'disabled' : ''}>
        <span class="menu-ico">${it.icon ? icon(it.icon) : ''}</span><span class="menu-label">${esc(it.label)}</span>${it.hint ? `<em>${esc(it.hint)}</em>` : ''}</button>`;
    }).join('');
    document.body.appendChild(el);
    const r = anchor.getBoundingClientRect ? anchor.getBoundingClientRect() : { left: anchor.x, right: anchor.x, top: anchor.y, bottom: anchor.y, width: 0, height: 0 };
    const mw = el.offsetWidth, mh = el.offsetHeight;
    let left = opts.align === 'right' ? r.right - mw : r.left;
    let top = r.bottom + 6;
    if (left + mw > innerWidth - 8) left = innerWidth - mw - 8;
    if (left < 8) left = 8;
    if (top + mh > innerHeight - 8) top = Math.max(8, r.top - mh - 6);
    el.style.left = left + 'px';
    el.style.top = top + 'px';
    el.querySelectorAll('[data-i]').forEach(b => {
      b.addEventListener('click', (e) => {
        e.stopPropagation();
        const it = items[Number(b.dataset.i)];
        closeMenu();
        if (it.onClick) it.onClick();
      });
    });
    const onDown = (e) => { if (!el.contains(e.target)) closeMenu(); };
    const onKey = (e) => { if (e.key === 'Escape') { e.stopPropagation(); closeMenu(); } };
    document.addEventListener('mousedown', onDown, true);
    document.addEventListener('keydown', onKey, true);
    window.addEventListener('resize', closeMenu);
    openMenu = { el, onDown, onKey };
    return el;
  }

  function switchHTML(attrs, checked, label) {
    return `<button class="switch" type="button" role="switch" aria-checked="${checked}" aria-label="${esc(label || '')}" ${attrs}> <span class="switch-dot"></span></button>`;
  }

  return { esc, icon, fmtTime, fmtTotal, fmtCount, fmtRel, fmtDay, toast, modal, confirm, menu, closeMenu, switchHTML, lockScroll };
})();
