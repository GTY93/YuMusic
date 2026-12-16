/* YuMusic 3.0 — 封面与头像地址（真实曲库封面由后端提供，缺失时使用默认封面） */
window.YM = window.YM || {};

YM.art = (function () {
  const DEFAULT_COVER = 'assets/default-cover.svg';
  const DEFAULT_AVATAR = 'assets/default-avatar.svg';

  function cover(album) {
    if (!album || !album.id) return DEFAULT_COVER;
    const v = album.coverVersion ? '?v=' + encodeURIComponent(album.coverVersion) : '';
    return 'api/albums/' + encodeURIComponent(album.id) + '/cover' + v;
  }

  function hero(album) {
    const src = cover(album);
    return { wide: src, square: src };
  }

  function avatar(artist) {
    if (!artist || !artist.id) return DEFAULT_AVATAR;
    return 'api/artists/' + encodeURIComponent(artist.id) + '/avatar';
  }

  return { cover, hero, avatar, DEFAULT_COVER, DEFAULT_AVATAR };
})();
