/**
 * EduData Concept - Apps Script backend (Web App)
 *
 * FunÃ§Ãµes:
 *  - autenticaÃ§Ã£o simples contra a sheet "utilizadores";
 *  - sincronizaÃ§Ã£o das colecÃ§Ãµes na sheet "docs" (contrato compatÃ­vel com o Go);
 *  - publicaÃ§Ã£o de retratos (snapshots) JSON na pasta do Google Drive, para o
 *    bootstrap dos computadores/distritos ler o mesmo layout que o backend Go;
 *  - validaÃ§Ã£o de chave, colecÃ§Ã£o, ids e tamanho; carimbo `recebido` do
 *    servidor para o cursor de sincronizaÃ§Ã£o ser monotÃ³nico.
 *
 * PublicaÃ§Ã£o: Implementar > Web App (Execute as Me / Anyone with link ou
 * domÃ­nio). POST JSON. Definir nas Propriedades do Script:
 *   CHAVE    (opcional) token partilhado exigido nos pedidos de escrita;
 *   PASTA_ID (opcional) id da pasta do Drive usada por publicarSnapshot.
 */
const SHEET_DOCS = 'docs';
const SHEET_USERS = 'utilizadores';
const SHEET_PRESENCA = 'presenca';

const COLS = {
  fichas: true, resumo: true, escolas: true, alfa: true, centros: true,
  utilizadores: true, config: true, registo: true, mensagens: true,
  populacao: true, conflitos: true
};
const PARTIDAS = { fichas: true, alfa: true, resumo: true };
const DOC_HEADERS = ['id', 'colecao', 'doc_id', 'dist', 'para', 'ano', 'em', 'recebido', 'origem', 'autor', 'apagado', 'dados'];
const MAX_DOCS = 2000;
const MAX_BYTES = 4 * 1024 * 1024;
const PAGINA = 500;

function doPost(e) {
  try {
    const body = e && e.postData && e.postData.contents ? JSON.parse(e.postData.contents) : {};
    const err = validar_(body);
    if (err) return json_({ ok: false, erro: err });
    return json_(handle_(body));
  } catch (err) {
    return json_({ ok: false, erro: String((err && err.message) || err) });
  }
}
function doGet() { return json_({ ok: true, servico: 'EduData Apps Script' }); }

function json_(obj) {
  return ContentService.createTextOutput(JSON.stringify(obj)).setMimeType(ContentService.MimeType.JSON);
}

function prop_(k) { return PropertiesService.getScriptProperties().getProperty(k) || ''; }
function ss_() { return SpreadsheetApp.getActiveSpreadsheet(); }

function sheet_(name, headers) {
  const s = ss_();
  let sh = s.getSheetByName(name);
  if (!sh) {
    sh = s.insertSheet(name);
    if (headers && headers.length) sh.appendRow(headers);
  } else if (headers && headers.length && sh.getLastRow() === 0) {
    sh.appendRow(headers);
  }
  return sh;
}

// Garante que todas as colunas pedidas existem, sem depender da ordem.
function cabecalho_(sh, headers) {
  const last = sh.getLastColumn();
  const atuais = last ? sh.getRange(1, 1, 1, last).getValues()[0].map(String) : [];
  const faltam = headers.filter((h) => atuais.indexOf(h) < 0);
  if (faltam.length) {
    sh.getRange(1, atuais.length + 1, 1, faltam.length).setValues([faltam]);
  }
  return indice_(sh);
}
function indice_(sh) {
  const last = sh.getLastColumn();
  const hdr = sh.getRange(1, 1, 1, last).getValues()[0].map(String);
  const idx = {};
  hdr.forEach((h, i) => { if (h) idx[h] = i; });
  return idx;
}

function validar_(req) {
  const chave = prop_('CHAVE');
  const op = String(req.op || '');
  const escrita = op === 'push' || op === 'publicar' || op === 'publicarSnapshot';
  if (chave && escrita && String(req.chave || '') !== chave) return 'chave invÃ¡lida';
  if (escrita && req.colecao && !COLS[String(req.colecao)]) return 'coleÃ§Ã£o invÃ¡lida';
  return '';
}

function safeId_(v) {
  return String(v || '').replace(/[^a-zA-Z0-9._-]+/g, '_').replace(/^_+|_+$/g, '').slice(0, 120) || 'doc';
}

function handle_(req) {
  const op = String(req.op || '');
  const colecao = String(req.colecao || '');
  const arg = req.arg;
  switch (op) {
    case 'entrar': return entrar_(req);
    case 'sair': return { ok: true };
    case 'ping': return ping_(req);
    case 'quem': return quem_(req);
    case 'contas': return contas_();
    case 'push': return push_(colecao, arg || req.docs || req.rows || [], req);
    case 'pull': return pull_(colecao, arg || {});
    case 'pullTudo': return pull_(colecao, Object.assign({}, arg || {}, { tudo: true, limit: Number((arg && arg.limit) || PAGINA) }));
    case 'pullIds': return pullIds_(colecao, arg);
    case 'bootstrap': return bootstrap_(colecao, arg || {});
    case 'manifesto': return manifesto_();
    case 'publicarSnapshot': return publicarSnapshot_(req);
    case 'publicar': return publicar_(arg, req);
    case 'teste': return { ok: true, mensagem: 'Apps Script OK', chave: prop_('CHAVE') ? 'definida' : 'livre' };
    default: return { ok: false, erro: 'operaÃ§Ã£o desconhecida: ' + op };
  }
}

function hash_(senha, sal) {
  const bytes = Utilities.computeDigest(Utilities.DigestAlgorithm.SHA_256, sal + ':' + senha, Utilities.Charset.UTF_8);
  return bytes.map((b) => ('0' + ((b < 0 ? b + 256 : b).toString(16))).slice(-2)).join('');
}
function tokenFor_(email) {
  return Utilities.base64EncodeWebSafe(email + '|' + new Date().getTime() + '|' + Math.random());
}

function entrar_(req) {
  const email = String(req.email || '').trim().toLowerCase();
  const senha = String(req.senha || '');
  if (!email || !senha) return { ok: false, erro: 'email e palavra-passe obrigatÃ³rios' };
  const sh = sheet_(SHEET_USERS, ['email', 'nome', 'perfil', 'dist', 'activo', 'sal', 'hash', 'token', 'papel']);
  const values = sh.getDataRange().getValues();
  const hdr = values.shift() || [];
  const idx = Object.fromEntries(hdr.map((h, i) => [String(h), i]));
  for (let i = 0; i < values.length; i++) {
    const row = values[i];
    if (String(row[idx.email] || '').toLowerCase() !== email) continue;
    const activo = row[idx.activo];
    if (activo === false || String(activo) === 'false' || String(activo) === '0') return { ok: false, erro: 'Conta desactivada.' };
    const sal = String(row[idx.sal] || '');
    const h = String(row[idx.hash] || '');
    if (!sal || !h) return { ok: false, erro: 'Conta sem palavra-passe definida no servidor.' };
    if (hash_(senha, sal) !== h) return { ok: false, erro: 'Palavra-passe incorrecta.' };
    const token = tokenFor_(email);
    sh.getRange(i + 2, idx.token + 1).setValue(token);
    return { ok: true, email, nome: row[idx.nome] || '', perfil: row[idx.perfil], dist: row[idx.dist], papel: row[idx.papel] || '', token };
  }
  return { ok: false, erro: 'Utilizador nÃ£o encontrado.' };
}

function contas_() {
  const sh = sheet_(SHEET_USERS, ['email', 'nome', 'perfil', 'dist', 'activo', 'sal', 'hash', 'token', 'papel']);
  const values = sh.getDataRange().getValues();
  const hdr = values.shift() || [];
  const idx = Object.fromEntries(hdr.map((h, i) => [String(h), i]));
  const contas = values.filter((r) => String(r[idx.email] || '').trim()).map((r) => ({
    user_id: String(r[idx.email] || ''),
    email: String(r[idx.email] || ''),
    nome: r[idx.nome] || '',
    perfil: r[idx.perfil],
    dist: r[idx.dist],
    activo: !(r[idx.activo] === false || String(r[idx.activo]) === 'false' || String(r[idx.activo]) === '0'),
    papel: r[idx.papel] || ((Number(r[idx.perfil]) === 3 || Number(r[idx.perfil]) === 2) ? 'provincial' : 'distrital')
  }));
  return { ok: true, contas };
}

function ping_(req) {
  const a = req.arg || {};
  const dados = a.dados || {};
  const email = String(req.email || dados.utilizador || '').trim().toLowerCase();
  const sh = sheet_(SHEET_PRESENCA, ['id', 'email', 'nome', 'dist', 'perfil', 'em', 'dados']);
  const id = String(a.id || ('presenca/' + email));
  const em = new Date().toISOString();
  const values = sh.getDataRange().getValues();
  const hdr = values.shift() || [];
  const idx = Object.fromEntries(hdr.map((h, i) => [String(h), i]));
  for (let i = 0; i < values.length; i++) {
    if (String(values[i][idx.id]) === id) {
      const row = i + 2;
      sh.getRange(row, idx.email + 1, 1, 6).setValues([[email, dados.nome || '', dados.dist || '', dados.perfil || '', em, JSON.stringify(dados)]]);
      return { ok: true };
    }
  }
  sh.appendRow([id, email, dados.nome || '', dados.dist || '', dados.perfil || '', em, JSON.stringify(dados)]);
  return { ok: true };
}

function quem_(req) {
  const sh = sheet_(SHEET_PRESENCA, ['id', 'email', 'nome', 'dist', 'perfil', 'em', 'dados']);
  const values = sh.getDataRange().getValues();
  const hdr = values.shift() || [];
  const idx = Object.fromEntries(hdr.map((h, i) => [String(h), i]));
  const cutoff = Date.now() - (Number((req.arg || 180)) * 1000);
  const docs = [];
  values.forEach((r) => {
    const em = String(r[idx.em] || '');
    const t = Date.parse(em);
    if (!t || t < cutoff) return;
    let dados = {};
    try { dados = JSON.parse(String(r[idx.dados] || '{}')); } catch (e) { dados = {}; }
    docs.push({ dados, em });
  });
  return { ok: true, docs };
}

function docsSheet_() {
  const sh = sheet_(SHEET_DOCS, DOC_HEADERS);
  cabecalho_(sh, DOC_HEADERS);
  return sh;
}

// Carimbo de recepÃ§Ã£o monotÃ³nico (pode ser igual ou posterior, nunca anterior
// ao Ãºltimo emitido) para o cursor `recebido` nunca andar para trÃ¡s.
function recebido_() {
  const lock = LockService.getScriptLock();
  try { lock.waitLock(20000); } catch (e) { /* segue sem lock */ }
  try {
    const p = PropertiesService.getScriptProperties();
    const ultimo = Number(p.getProperty('ULTIMO_RECEBIDO') || 0);
    const agora = Date.now();
    const t = agora > ultimo ? agora : ultimo + 1;
    p.setProperty('ULTIMO_RECEBIDO', String(t));
    return new Date(t).toISOString();
  } finally {
    try { lock.releaseLock(); } catch (e) {}
  }
}

function push_(colecao, arg, req) {
  const rows = Array.isArray(arg) ? arg : [];
  if (!colecao) return { ok: false, erro: 'coleÃ§Ã£o em falta' };
  if (!COLS[colecao]) return { ok: false, erro: 'coleÃ§Ã£o invÃ¡lida' };
  if (rows.length > MAX_DOCS) return { ok: false, erro: 'demasiados registos num sÃ³ pedido' };

  const lock = LockService.getScriptLock();
  try { lock.waitLock(30000); } catch (e) { return { ok: false, erro: 'servidor ocupado; tente de novo' }; }
  try {
    const sh = docsSheet_();
    const values = sh.getDataRange().getValues();
    values.shift();
    const idx = indice_(sh);
    const map = {};
    values.forEach((r, i) => { map[String(r[idx.id] || '')] = i + 2; });

    const recebido = recebido_();
    const aceites = [];
    const recusados = [];
    const largura = sh.getLastColumn();
    rows.forEach((item) => {
      const docId = String(item.id || '');
      if (!docId || docId.length > 200) { recusados.push({ id: docId, erro: 'id invÃ¡lido' }); return; }
      const dados = item.dados || item.doc || item.v || {};
      let texto = JSON.stringify(dados);
      if (texto.length > MAX_BYTES) { recusados.push({ id: docId, erro: 'registo demasiado grande' }); return; }
      const id = colecao + '__' + safeId_(docId);
      const em = item.em || item.criado || recebido;
      const line = new Array(largura).fill('');
      line[idx.id] = id;
      line[idx.colecao] = colecao;
      line[idx.doc_id] = docId;
      line[idx.dist] = item.dist != null ? item.dist : '';
      line[idx.para] = item.para != null ? item.para : '';
      line[idx.ano] = item.ano != null ? item.ano : '';
      line[idx.em] = em;
      line[idx.recebido] = recebido;
      line[idx.origem] = item.origem || '';
      line[idx.autor] = item.autor || req.email || '';
      line[idx.apagado] = item.apagado ? true : false;
      line[idx.dados] = texto;
      if (map[id]) sh.getRange(map[id], 1, 1, largura).setValues([line]);
      else sh.appendRow(line);
      aceites.push(docId);
    });
    return { ok: true, n: aceites.length, aceites, recusados, recebido, conflitos: [] };
  } finally {
    try { lock.releaseLock(); } catch (e) {}
  }
}

function lerDocs_() {
  const sh = docsSheet_();
  const values = sh.getDataRange().getValues();
  values.shift();
  const idx = indice_(sh);
  return values.map((r) => {
    let dados = {};
    try { dados = JSON.parse(String(r[idx.dados] || '{}')); } catch (e) { dados = {}; }
    return {
      id: String(r[idx.doc_id] || ''),
      colecao: String(r[idx.colecao] || ''),
      dist: r[idx.dist],
      para: r[idx.para],
      ano: r[idx.ano],
      em: String(r[idx.em] || ''),
      recebido: String(r[idx.recebido] || r[idx.em] || ''),
      origem: r[idx.origem] || '',
      autor: r[idx.autor] || '',
      apagado: r[idx.apagado] === true || String(r[idx.apagado]) === 'true',
      dados: dados,
      doc: dados
    };
  });
}

function pull_(colecao, arg) {
  const a = arg || {};
  const campo = String(a.campo || 'recebido');
  const since = String(a.desde || a.since || '');
  const limite = Math.max(1, Math.min(Number(a.limit || a.limite || PAGINA), MAX_DOCS));
  const offset = Math.max(0, Number(a.offset || 0));
  const ano = a.ano != null && a.ano !== '' ? String(a.ano) : '';
  const dist = a.dist != null && a.dist !== '' ? String(a.dist) : '';

  const todos = lerDocs_()
    .filter((d) => !colecao || d.colecao === String(colecao))
    .filter((d) => !ano || String(d.ano) === ano)
    .filter((d) => !dist || String(d.dist) === dist)
    .filter((d) => !since || String(d[campo] || d.em || '') > since)
    .sort((x, y) => String(x[campo] || x.em).localeCompare(String(y[campo] || y.em)));

  const pagina = todos.slice(offset, offset + limite);
  let nextSince = since;
  pagina.forEach((d) => { const k = String(d[campo] || d.em || ''); if (k > nextSince) nextSince = k; });
  const concluido = offset + pagina.length >= todos.length;
  return {
    ok: true, docs: pagina, rows: pagina, campo,
    nextSince, cursor: nextSince, offset: offset + pagina.length,
    total: todos.length, concluido
  };
}

function pullIds_(colecao, arg) {
  const ids = Array.isArray(arg) ? arg.map(String) : [];
  const want = Object.fromEntries(ids.map((id) => [id, true]));
  const docs = lerDocs_().filter((d) => d.colecao === String(colecao || '') && want[d.id]);
  return { ok: true, docs, rows: docs, falhasCifra: [] };
}

function bootstrap_(colecao, arg) {
  const man = manifesto_();
  if (!colecao) return { ok: true, manifest: man, colecoes: Object.keys(man.colecoes) };
  const pagina = pull_(colecao, { desde: '', campo: 'recebido', limit: Number(arg.limit || PAGINA), offset: Number(arg.offset || 0), ano: arg.ano, dist: arg.dist });
  pagina.manifest = man;
  return pagina;
}

function manifesto_() {
  const docs = lerDocs_();
  const colecoes = {};
  docs.forEach((d) => {
    const c = d.colecao || 'outros';
    const o = colecoes[c] || (colecoes[c] = { n: 0, emMax: '', partes: {} });
    o.n++;
    const k = d.recebido || d.em;
    if (k > o.emMax) o.emMax = k;
    if (PARTIDAS[c]) {
      const parte = String(d.id || '').split('_')[0] || 'outros';
      o.partes[parte] = (o.partes[parte] || 0) + 1;
    }
  });
  const cursor = docs.reduce((m, d) => { const k = d.recebido || d.em || ''; return k > m ? k : m; }, '');
  return { ok: true, formato: 'educdata.drive.v1', geradoEm: new Date().toISOString(), cursor, versaoApp: '1.0.0', colecoes };
}

// ---------------------------------------------------------------- Drive ----

function pastaRaiz_(req) {
  const id = String((req && req.pastaId) || prop_('PASTA_ID') || '').trim();
  if (!id) throw new Error('Defina PASTA_ID nas Propriedades do Script (ou envie pastaId).');
  return DriveApp.getFolderById(id);
}

function subpasta_(pai, nome) {
  const it = pai.getFoldersByName(nome);
  return it.hasNext() ? it.next() : pai.createFolder(nome);
}

function escreverJson_(pasta, nome, obj) {
  const texto = JSON.stringify(obj);
  const it = pasta.getFilesByName(nome);
  let f;
  if (it.hasNext()) { f = it.next(); f.setContent(texto); }
  else { f = pasta.createFile(nome, texto, MimeType.PLAIN_TEXT); }
  const sha = Utilities.computeDigest(Utilities.DigestAlgorithm.SHA_256, texto, Utilities.Charset.UTF_8)
    .map((b) => ('0' + ((b < 0 ? b + 256 : b).toString(16))).slice(-2)).join('');
  return { nome, id: f.getId(), sha256: sha, tam: texto.length };
}

function publicarSnapshot_(req) {
  const raiz = pastaRaiz_(req);
  const docs = lerDocs_();
  const porColecao = {};
  docs.forEach((d) => {
    const c = d.colecao || 'outros';
    (porColecao[c] || (porColecao[c] = [])).push(d);
  });

  const colecoesDir = subpasta_(raiz, 'colecoes');
  const partesDir = subpasta_(raiz, 'partes');
  const configDir = subpasta_(raiz, 'config');
  const manifest = { formato: 'educdata.drive.v1', geradoEm: new Date().toISOString(), versaoApp: '1.0.0', cursor: '', colecoes: {} };
  const ficheiros = [];

  Object.keys(porColecao).forEach((c) => {
    const lista = porColecao[c];
    let emMax = '';
    lista.forEach((d) => { const k = d.recebido || d.em || ''; if (k > emMax) emMax = k; });
    if (PARTIDAS[c]) {
      const grupos = {};
      lista.forEach((d) => {
        const parte = String(d.id || '').split('_')[0] || 'outros';
        (grupos[parte] || (grupos[parte] = {}))[d.id] = d.dados;
      });
      const dir = subpasta_(partesDir, c);
      const partes = [];
      Object.keys(grupos).sort().forEach((p) => {
        const r = escreverJson_(dir, p + '.json', grupos[p]);
        ficheiros.push(r);
        partes.push(p);
      });
      manifest.colecoes[c] = { partes, prefixo: 'partes/' + c + '/', emMax, n: lista.length };
    } else if (c === 'config') {
      lista.forEach((d) => {
        const r = escreverJson_(configDir, safeId_(d.id) + '.json', d.dados);
        ficheiros.push(r);
      });
      manifest.colecoes[c] = { prefixo: 'config/', n: lista.length, emMax };
    } else {
      const mapa = {};
      lista.forEach((d) => { mapa[d.id] = d.dados; });
      const r = escreverJson_(colecoesDir, safeId_(c) + '.json', mapa);
      ficheiros.push(r);
      manifest.colecoes[c] = { ficheiro: 'colecoes/' + safeId_(c) + '.json', n: lista.length, emMax, sha256: r.sha256 };
    }
    if (emMax > manifest.cursor) manifest.cursor = emMax;
  });

  manifest.geradoEm = new Date().toISOString();
  const rm = escreverJson_(raiz, 'manifest.json', manifest);
  ficheiros.push(rm);
  return { ok: true, pastaId: raiz.getId(), geradoEm: manifest.geradoEm, cursor: manifest.cursor, ficheiros: ficheiros.length, lista: ficheiros };
}

function publicar_(arg, req) {
  // Marca de publicaÃ§Ã£o (por ano) guardada como documento de config.
  const ano = arg && arg.ano;
  const sh = docsSheet_();
  const idx = indice_(sh);
  const docId = 'publicacao_' + String(ano || '');
  const id = 'config__' + safeId_(docId);
  const dados = { ano: ano, publicado: !(arg && arg.retirar), em: new Date().toISOString(), por: req.email || '' };
  const recebido = recebido_();
  const largura = sh.getLastColumn();
  const line = new Array(largura).fill('');
  line[idx.id] = id;
  line[idx.colecao] = 'config';
  line[idx.doc_id] = docId;
  line[idx.em] = dados.em;
  line[idx.recebido] = recebido;
  line[idx.autor] = req.email || '';
  line[idx.apagado] = false;
  line[idx.dados] = JSON.stringify(dados);
  sh.appendRow(line);
  return { ok: true };
}

