// 检查 HTML 中引用的本地 JS / CSS / 图片 / 图标文件是否真实存在。
// 用法：node scripts/check-assets.mjs
import { readFileSync, existsSync, readdirSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..', 'web');
const htmlFiles = readdirSync(root).filter((f) => f.endsWith('.html'));
let checked = 0;
const missing = [];

for (const file of htmlFiles) {
  const html = readFileSync(join(root, file), 'utf8');
  const re = /(?:src|href)\s*=\s*["']([^"']+)["']/g;
  let m;
  while ((m = re.exec(html))) {
    const ref = m[1].trim();
    if (!ref || ref.startsWith('#') || ref.startsWith('http:') || ref.startsWith('https:') || ref.startsWith('data:') || ref.startsWith('mailto:')) continue;
    const clean = ref.split('?')[0].split('#')[0].replace(/^\//, '');
    checked++;
    if (!existsSync(join(root, clean))) missing.push(`${file} -> ${ref}`);
  }
}

if (missing.length) {
  console.error('Missing referenced assets:\n' + missing.map((m) => '  - ' + m).join('\n'));
  process.exit(1);
}
console.log(`OK: ${htmlFiles.length} HTML files, ${checked} local references verified.`);
