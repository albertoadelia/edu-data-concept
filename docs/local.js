// Shim para modo Go (navegador): implementa window.educstat sobre a API HTTP do servidor Go.
// Mantém compatibilidade com a interface Electron original.
(() => {
  if (window.educstat) return; // já existe (modo Electron)

  // UI-12: as mensagens que o utilizador vê saem do dicionário, pelo CÓDIGO
  // devolvido pelo servidor (o texto bruto fica guardado em mensagemOriginal
  // para diagnóstico); sem código, mostra-se o texto do servidor.
  const MSG_ERRO = {
    SESSAO: 'A sessão expirou: entre de novo para continuar.',
    PERFIL: 'O seu perfil não permite esta operação.',
    ORIGEM: 'Pedido recusado por segurança.',
    PEDIDO: 'Pedido inválido ou acima do limite permitido.',
    LIMITE: 'Ficheiro ou dados acima do limite permitido.',
    COLECCAO: 'Colecção inválida ou reservada.',
    ARMAZENAMENTO: 'Não foi possível gravar na pasta de dados. Verifique o disco e tente de novo.',
    REDE: 'Sem ligação ao servidor. Tente de novo.',
    PALAVRAPASSE: 'Palavra-passe incorrecta ou conta indisponível.'
  };
  const msgErroDe = (r2) => {
    if (r2.codigo && MSG_ERRO[r2.codigo]) { r2.mensagemOriginal = r2.erro; return MSG_ERRO[r2.codigo]; }
    return r2.erro;
  };
  const postJSON = async (url, body) => {
    const r = await fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body ?? {}) });
    const t = await r.text();
    let r2;
    try { r2 = JSON.parse(t); } catch { return { erro: t || ('HTTP ' + r.status) }; }
    if (r2 && typeof r2.erro === 'string') r2.erro = msgErroDe(r2);
    return r2;
  };
  const getJSON = async (url) => {
    const r = await fetch(url);
    const t = await r.text();
    try { return JSON.parse(t); } catch { return null; }
  };

  const pickFiles = (exts, multiple) => new Promise((resolve) => {
    const inp = document.createElement('input');
    inp.type = 'file';
    inp.multiple = !!multiple;
    const list = Array.isArray(exts) ? exts.flat() : String(exts || '').split(',');
    const accept = list.map((x) => {
      x = String(x).trim().replace(/^\./, '');
      if (!x || x === '*') return '';
      return '.' + x;
    }).filter(Boolean).join(',');
    if (accept) inp.accept = accept;
    inp.onchange = async () => {
      const files = Array.from(inp.files || []);
      if (!files.length) return resolve(multiple ? { canceled: true, filePaths: [], files: [] } : null);
      const out = [];
      for (const f of files) {
        const buf = await f.arrayBuffer();
        out.push({ nome: f.name, dados: buf, name: f.name, data: buf, path: f.name });
      }
      if (multiple) return resolve({ canceled: false, filePaths: out.map(x=>x.nome), files: out, dados: out });
      resolve(out[0]);
    };
    inp.click();
  });

  const downloadBytes = async (nome, dados) => {
    let blob;
    if (dados instanceof Blob) blob = dados;
    else if (dados instanceof ArrayBuffer) blob = new Blob([dados]);
    else if (ArrayBuffer.isView(dados)) blob = new Blob([dados]);
    else if (typeof dados === 'string') blob = new Blob([dados], { type: 'application/octet-stream' });
    else if (dados && dados.data) {
      const arr = dados.data instanceof ArrayBuffer ? new Uint8Array(dados.data) : new Uint8Array(dados.data);
      blob = new Blob([arr]);
    } else {
      // fallback: ask server to echo as download
      const body = typeof dados === 'string' ? dados : JSON.stringify(dados);
      blob = new Blob([body], { type: 'application/octet-stream' });
    }
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = nome || 'ficheiro';
    document.body.appendChild(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 5000);
    return { status: 'saved', caminho: nome };
  };

  let fecharHandler = null;
  window.addEventListener('beforeunload', (e) => {
    if (typeof fecharHandler === 'function') {
      // fire and forget; can't truly await
      try { fecharHandler(); } catch {}
    }
  });

  const arrayBufferToBase64 = (buffer) => { const bytes = new Uint8Array(buffer); let binary=''; const chunk=0x8000; for(let i=0;i<bytes.length;i+=chunk){ binary += String.fromCharCode.apply(null, bytes.subarray(i,i+chunk)); } return btoa(binary); };
  const base64ToArrayBuffer = (b64) => { const bin = atob(b64); const bytes = new Uint8Array(bin.length); for(let i=0;i<bin.length;i++) bytes[i]=bin.charCodeAt(i); return bytes.buffer; };
  const noop = async () => ({ ok: false, erro: 'Disponível apenas na versão desktop (Electron).' });
  const noopNull = async () => null;
  const noopArr = async () => [];

  window.educstat = {
    // armazenamento
    load: (c) => postJSON('/api/db/load', { colecao: c }),
    save: (c, obj) => postJSON('/api/db/save', { colecao: c, dados: obj }),
    savePart: (c, parte, obj) => postJSON('/api/db/save-part', { colecao: c, chave: parte, dados: obj }),
    fimMigracao: (c) => postJSON('/api/db/fim-migracao', { colecao: c }),

    // info
    info: () => getJSON('/api/info'),
    // assistente Gemini (a chave fica no servidor, nunca no HTML)
    ia: (op, a) => postJSON('/api/ia/op', { op, a: a || {} }),
    chooseFolder: noopNull,
    reload: async () => { location.reload(); return true; },

    // auth
    hash: (senha, sal) => postJSON('/api/auth/hash', { senha, sal }),
    // entrada rápida: se o ecrã de entrada pediu PIN, a mesma chamada confere o PIN em vez da palavra-passe
    entrar: (utilizador, senha) => { const p = window.__pinPendente; window.__pinPendente = null; return p && p.id === String(utilizador || '').trim().toLowerCase() ? postJSON('/api/auth/pin', { op: 'entrar', utilizador: p.id, pin: p.pin }) : postJSON('/api/auth/entrar', { utilizador, senha }); },
    pin: (op, a) => postJSON('/api/auth/pin', { op, ...(a || {}) }),
    entrarVisitante: () => postJSON('/api/auth/visitante', {}),
    sair: () => postJSON('/api/auth/sair', {}),
    mudarSenha: (a) => postJSON('/api/auth/mudar-senha', a || {}),
    recuperacao: (op, dados) => postJSON('/api/auth/recuperacao', { op, ...(dados || {}) }),
    activarConta: (utilizador, senha) => postJSON('/api/auth/activar', { utilizador, senha }),
    entrarServidor: (email, senha) => postJSON('/api/auth/servidor', { email, senha }),

    // ficheiros
    saveFile: (nome, dados) => downloadBytes(nome, dados),
    openFile: async (exts) => {
      const f = await pickFiles(exts, false);
      if (!f) return null;
      return f; // {nome, dados:ArrayBuffer}
    },
    openFiles: async (exts, pasta) => {
      const r = await pickFiles(exts, true);
      return r;
    },
    copiarImagem: async (dataURL) => {
      try {
        const res = await fetch(String(dataURL));
        const blob = await res.blob();
        await navigator.clipboard.write([new ClipboardItem({ [blob.type]: blob })]);
        return true;
      } catch { return false; }
    },
    capturarEcra: noopNull,

    // cópias
    copiaAuto: async (texto) => {
      const r = await fetch('/api/copia-auto', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: typeof texto === 'string' ? texto : JSON.stringify(texto) });
      return r.json().catch(() => ({ ok: false }));
    },
    copias: async () => { const r = await getJSON('/api/copias/listar'); return (r && r.copias) || []; },
    lerCopia: async (n) => {
      const r = await fetch('/api/copias/ler?nome=' + encodeURIComponent(n));
      if (!r.ok) return null;
      return await r.arrayBuffer();
    },

    // diagnóstico
    diagnostico: {
      registar: (ctx, msg, sev) => postJSON('/api/diag/registar', { ctx, msg, sev }),
      ler: () => getJSON('/api/diag/ler'),
    },

    // pacote/selo
    selar: async (obj) => {
      const r = await fetch('/api/pac/selar', { method:'POST', headers:{'Content-Type':'application/json'}, body: JSON.stringify(obj ?? {}) });
      if(!r.ok) return null; return await r.arrayBuffer();
    },
    abrirPacote: async (buf) => {
      const body = buf instanceof ArrayBuffer ? buf : (buf && buf.buffer ? buf.buffer : buf);
      const r = await fetch('/api/pac/abrir', { method:'POST', headers:{'Content-Type':'application/octet-stream'}, body });
      return r.json().catch(()=>({ok:false,erro:'Resposta inválida'}));
    },
    // segurança / config
    segChave: (op, v) => postJSON('/api/seg/chave', { op, valor: v }),
    impressaoChave: () => getJSON('/api/seg/impressao'),
    cfgComputador: (op, a) => postJSON('/api/cfg/computador', { op, a }),
    servidor: (op, s) => postJSON('/api/net/servidor', { op, s }),
    netModo: (op, v) => postJSON('/api/net/modo', { op, v }),
    netSync: (cfg, op, arg) => postJSON('/api/net/sync', { op, arg }),
    // dados / actualizações
    dados: async (op, a) => {
      if (op === 'importar') {
        const f = await pickFiles(['edudata','json','zip'], false);
        if (!f) return null;
        const ab = f.dados instanceof ArrayBuffer ? f.dados : f.dados.buffer;
        const b64 = arrayBufferToBase64(ab);
        return postJSON('/api/dados/importar-upload', { nome: f.nome, dados: b64 });
      }
      return postJSON('/api/dados/op', { op, a });
    },
    // drive
    drive: (op, a) => postJSON('/api/drive/op', { op, a }),
    // importação Access / mdb
    importAccess: async (opts) => { const f = await pickFiles(['mdb','accdb'], false); if(!f) return null; const fd=new FormData(); fd.append('file', new Blob([f.dados]), f.nome); fd.append('opts', JSON.stringify(opts||{})); const r=await fetch('/api/mdb/convert-upload',{method:'POST',body:fd}); return r.json(); },
    mdbOpen: async () => { const f = await pickFiles(['mdb','accdb'], false); if(!f) return null; const fd=new FormData(); fd.append('file', new Blob([f.dados]), f.nome); const r=await fetch('/api/mdb/open',{method:'POST',body:fd}); return r.json(); },
    mdbRows: (t, o) => postJSON('/api/mdb/rows', { t, o }),
    mdbAll: (t, o) => postJSON('/api/mdb/all', { t, o }),
    mdbConvert: (opts) => postJSON('/api/mdb/convert', { opts }),
    accessExport: async (fichas, alfa) => {
      // In browser mode, let user pick the target .mdb/.accdb so Go can write and return it back.
      const f = await pickFiles(['mdb','accdb'], false);
      if (f) {
        const fd = new FormData();
        fd.append('mdb', new Blob([f.dados]), f.nome);
        fd.append('fichas', JSON.stringify(fichas || []));
        fd.append('alfa', JSON.stringify(alfa || []));
        const r = await fetch('/api/access/export-upload', { method: 'POST', body: fd }).then(x=>x.json()).catch(()=>({ok:false,erro:'Resposta inválida'}));
        if (r && r.mdbB64) {
          await downloadBytes(r.mdbNome || f.nome, new Blob([base64ToArrayBuffer(r.mdbB64)]));
        } else if (r && r.zipB64) {
          await downloadBytes(r.zipNome || 'educstat_access_csv.zip', new Blob([base64ToArrayBuffer(r.zipB64)]));
        }
        return r;
      }
      // fallback: CSV package
      const r = await postJSON('/api/access/export', { fichas, alfa });
      if (r && r.zipB64) { await downloadBytes(r.zipNome || 'educstat_access_csv.zip', new Blob([base64ToArrayBuffer(r.zipB64)])); }
      return r;
    },
    accessCsv: async (fichas, alfa) => {
      const r = await postJSON('/api/access/csv', { fichas, alfa });
      if (r && r.zipB64) { await downloadBytes(r.zipNome || 'educstat_csv.zip', new Blob([base64ToArrayBuffer(r.zipB64)])); }
      return r;
    },
    // relatórios
    relPdf: async (html, nome, opts) => {
      const r = await fetch('/api/rel/pdf', { method:'POST', headers:{'Content-Type':'application/json'}, body: JSON.stringify({ html, nome, opts }) });
      if(!r.ok) { let t=''; try{t=await r.text();}catch{} return { status:'erro', erro:t||('HTTP '+r.status) }; }
      const blob = await r.blob();
      await downloadBytes(nome || 'relatorio.pdf', blob);
      return { status:'saved' };
    },
    relDocx: async (doc, nome) => {
      const r = await fetch('/api/rel/docx', { method:'POST', headers:{'Content-Type':'application/json'}, body: JSON.stringify({ doc, nome }) });
      if(!r.ok) { let t=''; try{t=await r.text();}catch{} return { status:'erro', erro:t||('HTTP '+r.status) }; }
      const blob = await r.blob();
      await downloadBytes(nome || 'relatorio.docx', blob);
      return { status:'saved' };
    },
    xlsxGraficos: async (buf, graficos) => {
      const ab = buf instanceof ArrayBuffer ? buf : (buf && buf.buffer ? buf.buffer.slice(buf.byteOffset||0,(buf.byteOffset||0)+(buf.byteLength||buf.length||0)) : buf);
      const b64 = arrayBufferToBase64(ab);
      const r = await postJSON('/api/xlsx/graficos', { buf: b64, graficos });
      if(r && r.buf) return base64ToArrayBuffer(r.buf);
      return buf;
    },
    // geo
    lerShapefile: async () => {
      const f = await pickFiles(['shp','zip'], false); if(!f) return null;
      const fd=new FormData(); fd.append('file', new Blob([f.dados]), f.nome); const r=await fetch('/api/geo/shp',{method:'POST',body:fd}); return r.json();
    },
    shapefileBytes: (a) => postJSON('/api/geo/shp-bytes', a),
    // sugestões / diário
    sugestaoServidor: (o) => postJSON('/api/sug/enviar', o || {}),
    sugestoes: (op, a) => postJSON('/api/sug/gerir', { op, a }),
    actConsulta: (a) => postJSON('/api/act/consulta', a || {}),
    actExportar: (a) => postJSON('/api/act/exportar', a || {}),
    privacidade: (op, a) => postJSON('/api/privacidade', { op, ...(a || {}) }),
    diarioImportacao: (op, a) => postJSON('/api/imp/diario', { op, a }),
    // janela (zoom tratado no browser; sair/ecrã inteiro no servidor desktop)
    janela: (a) => {
      try {
        if (a === 'zoomMais' || a === 'zoomMenos' || a === 'zoomNormal') {
          const atual = +(localStorage.getItem('educstatZoom') || 100);
          const novo = a === 'zoomNormal' ? 100 : Math.min(160, Math.max(70, atual + (a === 'zoomMais' ? 10 : -10)));
          document.documentElement.style.zoom = (novo === 100 ? '' : novo + '%');
          localStorage.setItem('educstatZoom', String(novo));
          try { window.dispatchEvent(new CustomEvent('educstat:zoom', { detail: novo })); } catch {}
          return Promise.resolve({ ok: true, zoom: novo });
        }
      } catch {}
      return postJSON('/api/janela', { a });
    },

    // eventos
    aoFechar: (fn) => { fecharHandler = fn; },
    prontoFechar: () => {},
    aoProgressoDados: (fn) => { window.__aoProgressoDados = fn; },
    aoRecusarLargado: (fn) => { window.__aoRecusarLargado = fn; },
    largar: () => [],

    teste: false,
  };
  // repõe o zoom escolhido em sessões anteriores
  try { const z = +(localStorage.getItem('educstatZoom') || 100); if (z !== 100) document.documentElement.style.zoom = z + '%'; } catch {}
})();

// Base de dados local com a mesma interface usada pela versão online (db, user, downloads).
(() => {
  const api = window.educstat;
  if (!api) return;
  const COLS = ['fichas', 'resumo', 'escolas', 'alfa', 'centros', 'utilizadores', 'config', 'registo', 'mensagens', 'populacao', 'conflitos'];
  const store = {}; const subs = new Set(); const timers = {}; const adiados = new Set();
  // fichas, alfa e resumo gravam-se por ano (só o ano alterado é reescrito)
  const PARTIDAS = new Set(['fichas', 'alfa', 'resumo']); const sujos = {};
  const parteDe = (id) => (String(id).split('_')[0] || 'outros').replace(/[^\w-]/g, '') || 'outros';
  const ready = Promise.all(COLS.map(async (c) => {
    const o = (await api.load(c)) || {}; if (o.__adiado) { adiados.add(c); store[c] = new Map(); return; } const migrar = o.__migrar; delete o.__migrar; if (o.__corrompidos) { (window.__corrompidos ||= []).push(...o.__corrompidos); delete o.__corrompidos; }
    store[c] = new Map(Object.entries(o));
    if (migrar && PARTIDAS.has(c)) { sujos[c] = new Set([...store[c].keys()].map(parteDe)); await gravar(c); await api.fimMigracao(c); }
  }));
  const cp = (x) => (x === undefined ? undefined : JSON.parse(JSON.stringify(x)));
  // gravações em fila por colecção; uma parte só deixa de estar pendente depois de gravada no disco (se falhar, fica para a próxima tentativa)
  const filas = {}; const pendente = {}; window.__erroGravar = null;
  // modo web: o servidor responde "gravado" (Drive confirmado) ou "pendente"
  // (ficou na fila local). Mantém o estado visível para a interface e dispara
  // um aviso no máximo uma vez por minuto para não inundar o utilizador.
  let avisoDriveEm = 0;
  const vistaGravacao = (r) => {
    if (!r || typeof r !== 'object' || !('gravado' in r)) return;
    window.__pendenteDrive = r.pendente ? { ...(r || {}), em: new Date() } : null;
    if (!r.pendente) return;
    const agora = Date.now();
    try { window.__aoPendenteDrive?.(r); } catch {}
    if (agora - avisoDriveEm > 60000) {
      avisoDriveEm = agora;
      try { window.__avisarPendenteDrive?.(r); } catch {}
    }
  };
  function gravar(c) {
    filas[c] = (filas[c] || Promise.resolve()).then(async () => {
      if (adiados.has(c)) return; // 1.31.0: ainda não lida do disco (antes de entrar): nunca se grava por cima
      try {
        if (!PARTIDAS.has(c)) { if (!pendente[c]) return; pendente[c] = false; try { vistaGravacao(await api.save(c, Object.fromEntries(store[c]))); } catch (e) { pendente[c] = true; throw e; } return; }
        for (const p of [...(sujos[c] || [])]) { const o = {}; for (const [k, v] of store[c]) if (parteDe(k) === p) o[k] = v; sujos[c].delete(p); try { vistaGravacao(await api.savePart(c, p, o)); } catch (e) { sujos[c].add(p); throw e; } }
        window.__erroGravar = null;
      } catch (e) { window.__erroGravar = { c, msg: String(e?.message || e), em: new Date() }; try { window.__aoErroGravar?.(window.__erroGravar); } catch {} }
    });
    return filas[c];
  }
  // espera que tudo o que está pendente fique gravado no disco
  async function flush() { for (const c of Object.keys(timers)) { clearTimeout(timers[c]); delete timers[c]; } for (const c of COLS) if (pendente[c] || sujos[c]?.size) gravar(c); await Promise.all(Object.values(filas)); return !window.__erroGravar; }
  const marcar = (c, id) => { if (PARTIDAS.has(c)) (sujos[c] ||= new Set()).add(parteDe(id)); else pendente[c] = true; };
  const persist = (c) => { clearTimeout(timers[c]); timers[c] = setTimeout(() => { delete timers[c]; gravar(c); }, 200); if (!window.__aSincronizar) { try { window.__aoAlterar?.(c); } catch {} } };
  // ao fechar a janela: o processo principal espera que esta fila termine (ver main.js, 'app:fechar')
  api.aoFechar?.(async () => { let ok = false; try { ok = await flush(); } catch {} if (!ok && !window.confirm('Não foi possível gravar tudo no disco (' + (window.__erroGravar?.msg || 'erro') + '). Fechar mesmo assim?')) return; api.prontoFechar(); });
  window.addEventListener('beforeunload', () => { for (const c of Object.keys(timers)) { clearTimeout(timers[c]); gravar(c); } });
  // avisos agrupados: uma importação de milhares de fichas não recalcula os ecrãs a cada ficha
  let tNot = null; const notify = () => { clearTimeout(tNot); tNot = setTimeout(() => { for (const s of [...subs]) { try { s(); } catch {} } }, 120); };
  // registos sem data própria recebem a hora da alteração (necessária para a sincronização); o que chega da sincronização mantém a sua
  const CARIMBO = new Set(['config', 'escolas', 'centros']);
  const carimbo = (c, d) => { if (CARIMBO.has(c) && d && typeof d === 'object' && !window.__aSincronizar) d.em = new Date().toISOString(); return d; };
  const split = (p) => { const i = p.lastIndexOf('/'); return [p.slice(0, i), p.slice(i + 1)]; };
  const snap = (c, id) => { const d = store[c]?.get(id); return { id, exists: d !== undefined, data: () => cp(d), metadata: { fromCache: false, hasPendingWrites: false } }; };
  function docRef(path) {
    const [c, id] = split(path);
    if (!store[c]) throw new TypeError('colecção desconhecida: ' + c);
    return {
      id, path,
      get: async () => snap(c, id),
      set: async (d) => { store[c].set(id, carimbo(c, cp(d))); marcar(c, id); persist(c); notify(); },
      update: async (d) => { if (!store[c].has(id)) throw { code: 'invalid_argument', message: 'não existe' }; store[c].set(id, carimbo(c, { ...store[c].get(id), ...cp(d) })); marcar(c, id); persist(c); notify(); },
      delete: async () => { store[c].delete(id); marcar(c, id); persist(c); notify(); },
      onSnapshot: (next) => { const s = () => next(snap(c, id)); subs.add(s); setTimeout(s, 0); return () => subs.delete(s); },
    };
  }
  function query(c, filters = [], order = null, lim = 0) {
    const run = () => {
      // filtra e ordena sobre os dados em memória; só copia os documentos que saem da consulta
      const ok = (o) => filters.every(([f, op, v]) => { const x = o?.[f]; return op === '==' ? x === v : op === '!=' ? x !== v : op === '>' ? x > v : op === '>=' ? x >= v : op === '<' ? x < v : op === '<=' ? x <= v : op === 'in' ? v.includes(x) : true; });
      let ids = []; for (const [id, o] of store[c] || new Map()) if (ok(o)) ids.push(id);
      if (order) { const g = (id) => store[c].get(id)?.[order[0]]; ids.sort((a, b) => { const x = g(a), y = g(b); return (x === y ? 0 : x === undefined ? 1 : y === undefined ? -1 : x > y ? 1 : -1) * (order[1] === 'desc' ? -1 : 1); }); }
      if (lim) ids = ids.slice(0, lim);
      const docs = ids.map((id) => snap(c, id));
      return { docs, size: docs.length, empty: !docs.length, docChanges: () => [], metadata: { fromCache: false, hasPendingWrites: false } };
    };
    return {
      where: (f, op, v) => query(c, [...filters, [f, op, v]], order, lim), orderBy: (f, d) => query(c, filters, [f, d], lim), limit: (n) => query(c, filters, order, n),
      get: async () => run(), onSnapshot: (next) => { const s = () => next(run()); subs.add(s); setTimeout(s, 0); return () => subs.delete(s); },
      doc: (id) => docRef(c + '/' + (id || Math.random().toString(36).slice(2))), add: async (d) => { const r = docRef(c + '/' + Math.random().toString(36).slice(2)); await r.set(d); return r; },
    };
  }
  // registos alterados depois de uma data (para a sincronização): percorre sem copiar e só copia os que mudaram
  const marcaDe = (o) => { let m = ''; for (const k of ['em', 'criado', 'senhaEm']) if (o && typeof o[k] === 'string' && o[k] > m) m = o[k]; return m; };
  const desde = (c, t) => { const out = []; for (const [id, o] of store[c] || new Map()) if (!t || marcaDe(o) > t) out.push(snap(c, id)); return out; };
  const db = { doc: docRef, collection: (c) => query(c), __desde: desde, __flush: flush };
  const user = {
    me: async () => { const s = window.__sessao || {}; return { id: s.utilizador || null, name: s.nome || '', avatarUrl: 'data:image/svg+xml,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24"><circle cx="12" cy="12" r="12" fill="#C2711A"/><text x="12" y="16" font-size="11" text-anchor="middle" fill="#fff" font-family="Arial">' + ((s.nome || '?')[0] || '?').toUpperCase() + '</text></svg>'), color: '#C2711A', email: null, isOwner: s.perfil === 3, canEdit: s.perfil === 3 }; },
    can: async (n) => (n === 'data.write' ? (window.__sessao?.perfil || 0) >= 2 : false),
    isOwner: async () => window.__sessao?.perfil === 3, canEdit: async () => window.__sessao?.perfil === 3,
    id: async () => window.__sessao?.utilizador || null,
    profiles: async (ids) => { const out = {}; for (const i of [].concat(ids)) { const u = store.utilizadores.get(String(i)); out[i] = { id: i, name: u?.nome || String(i || ''), avatarUrl: '', color: '#888', email: null, isMe: i === window.__sessao?.utilizador, guest: false }; } return out; },
  };
  const downloads = {
    save: async ({ filename, data }) => {
      const buf = data instanceof Blob ? await data.arrayBuffer() : data;
      const r = await api.saveFile(filename, buf);
      if (r.erro === 'visitante') { try { window.__aoVisitante?.(); } catch {} throw { code: 'declined', message: 'visitante' }; }
      if (r.status !== 'saved') throw { code: 'declined', message: 'cancelado' };
      return { status: 'saved', caminho: r.caminho };
    },
  };
  // 1.31.0: depois de entrar, lêem-se as colecções que ficaram para depois (o que já se escreveu entretanto prevalece)
  window.__carregarAdiados = async () => {
    await ready;
    for (const c of [...adiados]) {
      const o = (await api.load(c)) || {}; if (o.__adiado) continue;
      const migrar = o.__migrar; delete o.__migrar; if (o.__corrompidos) { (window.__corrompidos ||= []).push(...o.__corrompidos); delete o.__corrompidos; }
      const m = new Map(Object.entries(o)); for (const [k, v] of store[c]) m.set(k, v); store[c] = m; adiados.delete(c);
      if (migrar && PARTIDAS.has(c)) { sujos[c] = new Set([...store[c].keys()].map(parteDe)); await gravar(c); await api.fimMigracao(c); }
      else if (pendente[c] || sujos[c]?.size) gravar(c);
    }
    notify(); return !adiados.size;
  };
  window.__dbPronta = ready;
  window.claude = { use: async (n) => { await ready; return { db, user, downloads }[n] || null; } };
})();
