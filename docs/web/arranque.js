// EduData Concept — arranque da versão web (GitHub Pages / Vercel).
// O "servidor" Go corre dentro do navegador (edudata.wasm). Este ficheiro:
//  1) dá ao Go um sistema de ficheiros guardado no navegador (IndexedDB);
//  2) entrega-lhe os pedidos /api/... que a interface faz com fetch();
//  3) troca o que só existe no Windows (PDF pelo Edge, janela) pelo equivalente do navegador.
(() => {
  'use strict';
  const BD = 'edudata-web', LOJA = 'ficheiros';
  const enc = new TextEncoder();

  // ---------------- sistema de ficheiros em memória, gravado no IndexedDB ----------------
  const nos = new Map(); // caminho -> { dir: true } | { dados: Uint8Array, mtime }
  nos.set('/', { dir: true, mtime: Date.now() });
  const sujos = new Set(); let tGravar = null; let bd = null;
  const abrirBD = () => new Promise((ok, falha) => {
    const r = indexedDB.open(BD, 1);
    r.onupgradeneeded = () => r.result.createObjectStore(LOJA);
    r.onsuccess = () => ok(r.result); r.onerror = () => falha(r.error);
  });
  const gravarAgora = () => new Promise((ok) => {
    if (!bd || !sujos.size) return ok();
    const lista = [...sujos]; sujos.clear();
    const tx = bd.transaction(LOJA, 'readwrite'); const st = tx.objectStore(LOJA);
    for (const p of lista) { const n = nos.get(p); if (n) st.put(n.dir ? { dir: true, mtime: n.mtime } : { dados: n.dados.slice(0, tamanho(n)), mtime: n.mtime }, p); else st.delete(p); }
    tx.oncomplete = () => ok(); tx.onerror = () => { for (const p of lista) sujos.add(p); ok(); };
  });
  const marcar = (p) => { sujos.add(p); clearTimeout(tGravar); tGravar = setTimeout(gravarAgora, 250); };
  window.__eduGravarFicheiros = gravarAgora;
  addEventListener('pagehide', () => { gravarAgora(); });
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'hidden') gravarAgora(); });

  const norm = (p) => { const out = []; for (const s of String(p).split('/')) { if (!s || s === '.') continue; if (s === '..') out.pop(); else out.push(s); } return '/' + out.join('/'); };
  const pai = (p) => norm(p + '/..');
  const erro = (code, p) => { const e = new Error(code + ': ' + p); e.code = code; return e; };
  const C = { O_RDONLY: 0, O_WRONLY: 1, O_RDWR: 2, O_CREAT: 64, O_EXCL: 128, O_NOCTTY: 256, O_TRUNC: 512, O_APPEND: 1024, O_DIRECTORY: 65536, O_SYNC: 1052672 };
  const fds = new Map(); let proxFd = 10;
  const tamanho = (n) => (n.tam ?? n.dados.length);
  const estat = (p, n) => ({ dev: 1, ino: 1, mode: n.dir ? 0o40755 : 0o100644, nlink: 1, uid: 0, gid: 0, rdev: 0, size: n.dir ? 0 : tamanho(n), blksize: 4096, blocks: n.dir ? 0 : Math.ceil(tamanho(n) / 512), atimeMs: n.mtime, mtimeMs: n.mtime, ctimeMs: n.mtime, isDirectory: () => !!n.dir });
  const filhos = (p) => { const pref = p === '/' ? '/' : p + '/'; const s = new Set(); for (const k of nos.keys()) if (k !== p && k.startsWith(pref)) s.add(k.slice(pref.length).split('/')[0]); return [...s].sort(); };
  const consola = { 1: '', 2: '' }; const dec = new TextDecoder();
  const escreverConsola = (fd, buf) => { consola[fd] += dec.decode(buf); const i = consola[fd].lastIndexOf('\n'); if (i >= 0) { (fd === 2 ? console.warn : console.log)('[go]', consola[fd].slice(0, i)); consola[fd] = consola[fd].slice(i + 1); } return buf.length; };
  const F = {
    constants: C,
    writeSync(fd, buf) { if (fd === 1 || fd === 2) return escreverConsola(fd, buf); const n = F._write(fd, buf, 0, buf.length, null); return n; },
    _write(fd, buf, off, len, pos) {
      const f = fds.get(fd); if (!f) throw erro('EBADF', fd); const n = nos.get(f.p); if (!n || n.dir) throw erro('EISDIR', f.p);
      const tam = tamanho(n); const at = pos == null ? (f.flags & C.O_APPEND ? tam : f.pos) : pos; const fim = at + len;
      if (fim > n.dados.length) { const novo = new Uint8Array(Math.max(fim, Math.min(n.dados.length * 2, fim + 8 * 1048576))); novo.set(n.dados.subarray(0, tam)); n.dados = novo; }
      n.dados.set(buf.subarray(off, off + len), at); n.tam = Math.max(tam, fim); n.mtime = Date.now();
      if (pos == null) f.pos = fim; f.mud = true; return len;
    },
    write(fd, buf, off, len, pos, cb) { try { if (fd === 1 || fd === 2) return cb(null, escreverConsola(fd, buf.subarray(off, off + len))); cb(null, F._write(fd, buf, off, len, pos)); } catch (e) { cb(e); } },
    read(fd, buf, off, len, pos, cb) { try { const f = fds.get(fd); if (!f) throw erro('EBADF', fd); const n = nos.get(f.p); if (n.dir) throw erro('EISDIR', f.p); const at = pos == null ? f.pos : pos; const k = Math.max(0, Math.min(len, tamanho(n) - at)); buf.set(n.dados.subarray(at, at + k), off); if (pos == null) f.pos += k; cb(null, k); } catch (e) { cb(e); } },
    open(p, flags, mode, cb) {
      try {
        p = norm(p); let n = nos.get(p);
        if (n && (flags & C.O_CREAT) && (flags & C.O_EXCL)) throw erro('EEXIST', p);
        if (!n) { if (!(flags & C.O_CREAT)) throw erro('ENOENT', p); const d = nos.get(pai(p)); if (!d || !d.dir) throw erro('ENOENT', p); n = { dados: new Uint8Array(0), mtime: Date.now() }; nos.set(p, n); marcar(p); }
        if (!n.dir && (flags & C.O_TRUNC)) { n.dados = new Uint8Array(0); n.tam = 0; n.mtime = Date.now(); marcar(p); }
        const fd = proxFd++; fds.set(fd, { p, flags, pos: 0 }); cb(null, fd);
      } catch (e) { cb(e); }
    },
    close(fd, cb) { const f = fds.get(fd); fds.delete(fd); if (f?.mud) { const n = nos.get(f.p); if (n && !n.dir) { n.dados = n.dados.slice(0, tamanho(n)); n.tam = n.dados.length; } marcar(f.p); } cb(null); },
    fsync(fd, cb) { const f = fds.get(fd); if (f) marcar(f.p); cb(null); },
    fstat(fd, cb) { const f = fds.get(fd); if (!f) return cb(erro('EBADF', fd)); const n = nos.get(f.p); if (!n) return cb(erro('ENOENT', f.p)); cb(null, estat(f.p, n)); },
    stat(p, cb) { p = norm(p); const n = nos.get(p); n ? cb(null, estat(p, n)) : cb(erro('ENOENT', p)); },
    lstat(p, cb) { F.stat(p, cb); },
    mkdir(p, mode, cb) { p = norm(p); if (nos.has(p)) return cb(erro('EEXIST', p)); const d = nos.get(pai(p)); if (!d || !d.dir) return cb(erro('ENOENT', p)); nos.set(p, { dir: true, mtime: Date.now() }); marcar(p); cb(null); },
    readdir(p, cb) { p = norm(p); const n = nos.get(p); if (!n) return cb(erro('ENOENT', p)); if (!n.dir) return cb(erro('ENOTDIR', p)); cb(null, filhos(p)); },
    rename(a, b, cb) {
      a = norm(a); b = norm(b); const n = nos.get(a); if (!n) return cb(erro('ENOENT', a));
      if (n.dir) { const pref = a + '/'; for (const [k, v] of [...nos]) if (k.startsWith(pref)) { nos.delete(k); marcar(k); nos.set(b + k.slice(a.length), v); marcar(b + k.slice(a.length)); } }
      nos.delete(a); nos.set(b, n); marcar(a); marcar(b); cb(null);
    },
    unlink(p, cb) { p = norm(p); const n = nos.get(p); if (!n) return cb(erro('ENOENT', p)); if (n.dir) return cb(erro('EISDIR', p)); nos.delete(p); marcar(p); cb(null); },
    rmdir(p, cb) { p = norm(p); const n = nos.get(p); if (!n) return cb(erro('ENOENT', p)); if (filhos(p).length) return cb(erro('ENOTEMPTY', p)); nos.delete(p); marcar(p); cb(null); },
    ftruncate(fd, len, cb) { const f = fds.get(fd); if (!f) return cb(erro('EBADF', fd)); const n = nos.get(f.p); const d = new Uint8Array(len); d.set(n.dados.subarray(0, Math.min(len, tamanho(n)))); n.dados = d; n.tam = len; marcar(f.p); cb(null); },
    truncate(p, len, cb) { p = norm(p); const n = nos.get(p); if (!n) return cb(erro('ENOENT', p)); const d = new Uint8Array(len); d.set(n.dados.subarray(0, Math.min(len, tamanho(n)))); n.dados = d; n.tam = len; marcar(p); cb(null); },
    chmod(p, m, cb) { cb(null); }, fchmod(fd, m, cb) { cb(null); }, chown(p, u, g, cb) { cb(null); }, fchown(fd, u, g, cb) { cb(null); }, lchown(p, u, g, cb) { cb(null); },
    utimes(p, a, m, cb) { p = norm(p); const n = nos.get(p); if (n) { n.mtime = m * 1000; marcar(p); } cb(null); },
    link(a, b, cb) { cb(erro('ENOSYS', a)); }, symlink(a, b, cb) { cb(erro('ENOSYS', a)); }, readlink(p, cb) { cb(erro('EINVAL', p)); },
  };
  globalThis.fs = F;
  globalThis.path = { resolve: (...a) => norm(a.reduce((acc, x) => (String(x).startsWith('/') ? x : acc + '/' + x), '/')) };
  globalThis.process = { pid: 1, ppid: 0, getuid: () => 0, getgid: () => 0, geteuid: () => 0, getegid: () => 0, getgroups: () => [], umask: () => 0o22, cwd: () => '/', chdir: () => {}, platform: 'browser' };

  // ---------------- arranque do Go ----------------
  let prontoOk; const pronto = new Promise((r) => { prontoOk = r; });
  addEventListener('eduapi-pronta', () => prontoOk());
  const aviso = (t) => { const v = document.getElementById('view'); if (v) v.innerHTML = '<div class="loading">' + t + '</div>'; };
  async function arrancar() {
    try {
      bd = await abrirBD();
      await new Promise((ok) => { const tx = bd.transaction(LOJA, 'readonly'); const st = tx.objectStore(LOJA); const req = st.openCursor(); req.onsuccess = () => { const c = req.result; if (!c) return ok(); const v = c.value; nos.set(c.key, v.dir ? { dir: true, mtime: v.mtime } : { dados: v.dados, mtime: v.mtime, tam: v.dados.length }); c.continue(); }; req.onerror = () => ok(); });
      for (const d of ['/home', '/home/web', '/dados', '/tmp']) if (!nos.has(d)) nos.set(d, { dir: true, mtime: Date.now() });
      try { if (navigator.storage?.persist) await navigator.storage.persist(); } catch {}
      await new Promise((ok, falha) => { const s = document.createElement('script'); s.src = 'web/wasm_exec.js'; s.onload = ok; s.onerror = () => falha(new Error('wasm_exec.js em falta')); document.head.append(s); });
      const go = new Go();
      go.env = { HOME: '/home/web', TMPDIR: '/tmp', EDUDATA_DATA: '/dados', EDUDATA_MODE: 'desktop' };
      const resp = fetch('web/edudata.wasm');
      const { instance } = WebAssembly.instantiateStreaming ? await WebAssembly.instantiateStreaming(resp, go.importObject).catch(async () => WebAssembly.instantiate(await (await fetch('web/edudata.wasm')).arrayBuffer(), go.importObject)) : await WebAssembly.instantiate(await (await resp).arrayBuffer(), go.importObject);
      go.run(instance).then(() => aviso('O motor do EduData parou. Recarregue a página.'));
    } catch (e) {
      console.error(e); aviso('Não foi possível arrancar o EduData neste navegador (' + (e?.message || e) + '). Use um navegador recente (Chrome, Edge ou Firefox).');
    }
  }
  arrancar();

  // ---------------- fetch('/api/...') vai para o Go dentro da página ----------------
  const fetch0 = window.fetch.bind(window);
  window.fetch = async (input, init = {}) => {
    const url = new URL(typeof input === 'string' ? input : input.url, location.href);
    if (url.origin !== location.origin) return fetch0(input, init);
    // dados de base: primeiro os instalados no navegador; senão os do site
    const iData = url.pathname.indexOf('/data/');
    if (!url.pathname.includes('/api/') && iData >= 0) {
      await pronto;
      try { const o = await globalThis.eduApi('GET', url.pathname.slice(iData), '', null); if (o.status === 200) return new Response(o.corpo, { status: 200, headers: o.cabecalhos }); } catch {}
      return fetch0(input, init);
    }
    if (!url.pathname.includes('/api/')) return fetch0(input, init);
    const caminho = url.pathname.slice(url.pathname.indexOf('/api/')) + url.search;
    const metodo = (init.method || (typeof input !== 'string' && input.method) || 'GET').toUpperCase();
    let corpo = null, tipo = '';
    if (init.body != null) {
      const r = new Response(init.body); tipo = (init.headers && (init.headers['Content-Type'] || init.headers['content-type'])) || r.headers.get('content-type') || '';
      corpo = new Uint8Array(await r.arrayBuffer());
    }
    await pronto;
    const out = await globalThis.eduApi(metodo, caminho, tipo, corpo);
    if (metodo !== 'GET') marcarGravacao();
    return new Response(out.status === 204 ? null : out.corpo, { status: out.status, headers: out.cabecalhos });
  };
  let tG = null; const marcarGravacao = () => { clearTimeout(tG); tG = setTimeout(gravarAgora, 400); };

  // ---------------- o que muda no navegador ----------------
  document.documentElement.classList.add('modo-web');
  const ajustar = () => {
    const e = window.educstat; if (!e || e.__web) return; e.__web = true;
    // PDF: o navegador imprime (escolher "Guardar como PDF"); o Edge headless só existe no Windows
    e.relPdf = async (html, nome) => {
      const f = document.createElement('iframe'); f.style.cssText = 'position:fixed;right:0;bottom:0;width:0;height:0;border:0';
      document.body.append(f); const d = f.contentDocument; d.open(); d.write(String(html).replace('<head>', '<head><title>' + String(nome || 'relatorio').replace(/[<&]/g, '') + '</title>')); d.close();
      await new Promise((r) => setTimeout(r, 600)); f.contentWindow.focus(); f.contentWindow.print(); setTimeout(() => f.remove(), 60000);
      return { status: 'saved', caminho: nome };
    };
    const semWindows = async () => ({ ok: false, erro: 'Disponível só no programa para Windows (EduData Concept desktop).' });
    e.mdbOpen = semWindows; e.importAccess = semWindows; e.accessExport = semWindows; e.relDocx = async () => ({ status: 'erro', erro: 'O Word sai no programa para Windows. Na versão web use o PDF (Imprimir > Guardar como PDF).' });
    e.janela = async (a) => { if (a === 'ecra') { if (document.fullscreenElement) document.exitFullscreen(); else document.documentElement.requestFullscreen?.(); } return { ok: true }; };
  };
  document.addEventListener('DOMContentLoaded', ajustar);
})();
