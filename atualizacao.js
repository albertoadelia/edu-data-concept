;
// @ts-check
// EduData Concept — dados de base e actualizações (1.29.0)
// O instalador já não traz os dados de base (mapas de 2004 em diante, cadastro, resumos, população). Na primeira utilização,
// o programa transfere-os do repositório da DPE no GitHub (ou importa-os de um ficheiro .educdados trazido numa pen),
// confirma o SHA-256 do pacote e de cada ficheiro e só depois os põe em uso. O mesmo canal diz se há versão nova do programa
// e se essa actualização é obrigatória (só bloqueia quando o canal a marcar como obrigatória).
//
// Canal (JSON pequeno, no repositório):  educstat/canal.json
//   { "app":   { "versao": "1.29.0", "minima": "1.28.0", "obrigatoria": false, "notas": "…",
//                "instalador": { "nome": "…exe", "url": "https://github.com/…/releases/download/…", "sha256": "…", "tam": 0 },
//                "portatil":   { … } },
//     "dados": { "versao": "2026.11.10", "obrigatoria": false, "minApp": "1.29.0", "notas": "…",
//                "url": "https://raw.githubusercontent.com/…/educstat/dados/educstat-dados-2026.11.10.educdados", "sha256": "…", "tam": 0 } }
//
// Pacote .educdados = gzip de: "EDUCDADOS1\n" + cabeçalho JSON numa linha + "\n" + bytes de todos os ficheiros seguidos.
//   cabeçalho: { versao, criado, ficheiros: [{ f, tam, sha256, pos }] }
const fs = require('fs'); const path = require('path'); const crypto = require('crypto'); const zlib = require('zlib');

const CANAL_PADRAO = 'https://raw.githubusercontent.com/albertoadelia/edu-data-concept/main/educstat/canal.json';
const REPO = 'albertoadelia/edu-data-concept';
const API_GH = `https://api.github.com/repos/${REPO}`;
const HOSTS = new Set(['drive.google.com', 'drive.usercontent.google.com', 'docs.google.com', 'api.github.com', 'raw.githubusercontent.com', 'github.com', 'objects.githubusercontent.com', 'release-assets.githubusercontent.com', 'codeload.github.com']);
const OBRIG = ['codigos.json', 'escolas.json', 'resumo.json', 'centros.json', 'populacao.json'];
const MAGIA = 'EDUCDADOS1\n';
const LIM_PACOTE = 400 * 1048576; // descomprimido
const sha = (b) => crypto.createHash('sha256').update(b).digest('hex');
const cmpVersao = (a, b) => { const x = String(a || '0').split('.').map((n) => parseInt(n, 10) || 0), y = String(b || '0').split('.').map((n) => parseInt(n, 10) || 0); for (let i = 0; i < Math.max(x.length, y.length); i++) { const d = (x[i] || 0) - (y[i] || 0); if (d) return d > 0 ? 1 : -1; } return 0; };
// etiqueta da Release → versão: “v1.30.0” → “1.30.0”; aceita 1.25.0, 1.26.10, 2.1.0 (e recusa o que não for números)
const versaoDeTag = (t) => { const m = /^\s*v?(\d+(?:\.\d+){0,3})(?:[-+][\w.-]+)?\s*$/i.exec(String(t || '')); return m ? m[1] : null; };
// marca invisível no texto da Release: <!-- edudata: obrigatoria; minima=1.29.0 --> (também aceita “educstat:”)
const marcaRelease = (body) => { const m = /<!--\s*(?:edudata|educstat)\s*:([^>]*)-->/i.exec(String(body || '')); const o = { obrigatoria: false, minima: null }; if (!m) return o; o.obrigatoria = /\bobrigat[óo]ria\b/i.test(m[1]); const mi = /minima\s*=\s*v?([\d.]+)/i.exec(m[1]); if (mi) o.minima = mi[1]; return o; };
// escolhe o .exe da Release: o portátil quando o programa corre como portátil, senão o instalador
function assetExe(assets, portatil) {
  const exe = (assets || []).filter((a) => /\.exe$/i.test(a?.name || '') && a.browser_download_url);
  const porT = exe.find((a) => /port[áa]til|portable/i.test(a.name)); const inst = exe.find((a) => /instalador|setup|install/i.test(a.name)) || exe.find((a) => a !== porT);
  const a = portatil ? porT || inst : inst || porT; if (!a) return null;
  const d = /^sha256:([0-9a-f]{64})$/i.exec(String(a.digest || ''));
  return { nome: a.name, url: a.browser_download_url, tam: +a.size || 0, sha256: d ? d[1].toLowerCase() : null };
}
// converte uma Release da API do GitHub no formato usado pelo programa
function releaseParaApp(r, versaoActual, portatil) {
  const versao = versaoDeTag(r?.tag_name); if (!versao || r.draft) return null;
  const mk = marcaRelease(r.body);
  const todos = (r.assets || []).filter((a) => /\.exe$/i.test(a.name)).map((a) => ({ nome: a.name, tam: +a.size || 0, sha256: (/^sha256:([0-9a-f]{64})$/i.exec(String(a.digest || '')) || [])[1] || null, url: a.browser_download_url }));
  return { versao, etiqueta: r.tag_name, nome: r.name || r.tag_name, notas: String(r.body || '').replace(/<!--[\s\S]*?-->/g, '').trim(), data: r.published_at || r.created_at || null, url: r.html_url || `https://github.com/${REPO}/releases/tag/${r.tag_name}`,
    prerelease: !!r.prerelease, obrigatoria: mk.obrigatoria, minima: mk.minima, instalador: assetExe(r.assets, false), portatil: assetExe(r.assets, true), ficheiros: todos, escolhido: assetExe(r.assets, portatil), nova: cmpVersao(versao, versaoActual) > 0 };
}
const ESQUEMA_PACOTE = 2; // 1: 1.29–1.34 (só versão e ficheiros); 2: 1.35 com manifesto (anos, contagens)
const relOk = (f) => typeof f === 'string' && f.length < 200 && /^[\w-]+(\/[\w-]+)*\.json$/.test(f);

// cria o pacote (usado pelo script de publicação e pelos testes)
function criarPacote(dir, versao) {
  const lista = []; (function andar(d, rel) { for (const x of fs.readdirSync(d).sort()) { const p = path.join(d, x), r = rel ? rel + '/' + x : x; if (fs.statSync(p).isDirectory()) andar(p, r); else if (x.endsWith('.json') && x !== 'manifesto.json') lista.push(r); } })(dir, '');
  const partes = []; const ficheiros = []; let pos = 0;
  for (const f of lista) { const b = fs.readFileSync(path.join(dir, f)); ficheiros.push({ f, tam: b.length, sha256: sha(b), pos }); partes.push(b); pos += b.length; }
  // 1.35: manifesto — versão do esquema, anos, contagens de registos e SHA-256 de cada ficheiro (já em ficheiros[])
  const anos = [...new Set(lista.map((f) => (/^(\d{4})\//.exec(f) || /^alfa\/(\d{4})\.json$/.exec(f) || [])[1]).filter(Boolean).map(Number))].sort((a, b) => a - b);
  const registos = {}; for (const f of lista) { const a = (/^(\d{4})\//.exec(f) || [])[1]; if (!a) continue; try { const j = JSON.parse(fs.readFileSync(path.join(dir, f), 'utf8')); registos[a] = (registos[a] || 0) + (Array.isArray(j) ? j.length : Object.keys(j).length); } catch {} }
  const contar = (f) => { try { const j = JSON.parse(fs.readFileSync(path.join(dir, f), 'utf8')); return Array.isArray(j) ? j.length : Object.keys(j).length; } catch { return null; } };
  const cab = { versao, criado: new Date().toISOString(), esquema: ESQUEMA_PACOTE, app: 'EduData Concept', anos, contagens: { ficheiros: lista.length, registosPorAno: registos, escolas: contar('escolas.json'), centros: contar('centros.json'), populacao: contar('populacao.json') }, ficheiros };
  const bruto = Buffer.concat([Buffer.from(MAGIA + JSON.stringify(cab) + '\n'), ...partes]);
  const gz = zlib.gzipSync(bruto, { level: 9 });
  return { gz, cab, sha256: sha(gz), tam: gz.length };
}
// abre e verifica um pacote; devolve { cab, ler(f) }
function abrirPacote(gz) {
  let bruto; try { bruto = zlib.gunzipSync(gz, { maxOutputLength: LIM_PACOTE }); } catch (e) { throw new Error('O ficheiro de dados não é válido ou está estragado (' + (e.code || e.message) + ').'); }
  if (bruto.subarray(0, MAGIA.length).toString() !== MAGIA) throw new Error('O ficheiro não é um pacote de dados do EduData Concept.');
  const fim = bruto.indexOf(10, MAGIA.length); if (fim < 0) throw new Error('Pacote de dados incompleto.');
  const cab = JSON.parse(bruto.subarray(MAGIA.length, fim).toString('utf8')); const base = fim + 1;
  if (!cab || !/^[\w.-]{1,40}$/.test(String(cab.versao || '')) || !Array.isArray(cab.ficheiros)) throw new Error('Cabeçalho do pacote de dados inválido.');
  if (+cab.esquema > ESQUEMA_PACOTE) throw new Error(`O pacote de dados foi feito por uma versão mais nova do programa (esquema ${cab.esquema}). Actualize o EduData Concept.`);
  const mapa = new Map();
  for (const x of cab.ficheiros) {
    if (!relOk(x.f) || !(x.tam >= 0) || !(x.pos >= 0) || base + x.pos + x.tam > bruto.length) throw new Error('Entrada inválida no pacote: ' + String(x.f).slice(0, 60));
    const b = bruto.subarray(base + x.pos, base + x.pos + x.tam);
    if (sha(b) !== x.sha256) throw new Error('Ficheiro danificado no pacote (SHA-256 não confere): ' + x.f);
    mapa.set(x.f, b);
  }
  const falta = OBRIG.filter((f) => !mapa.has(f)); if (falta.length) throw new Error('Faltam ficheiros essenciais no pacote: ' + falta.join(', '));
  try { JSON.parse(mapa.get('codigos.json').toString('utf8')); JSON.parse(mapa.get('escolas.json').toString('utf8')); } catch { throw new Error('Ficheiros essenciais do pacote não se conseguem ler.'); }
  return { cab, mapa };
}

module.exports = function iniciar({ app, ipcMain, net, shell, dialog, APP_DIR, readCfg, writeCfg, exigirSessao, autenticado, getWin, pastaTransferencias, largar, adminProvincial, supa }) {
  const BASE = () => path.join(app.getPath('userData'), 'Base');
  // os testes e a versão de desenvolvimento podem usar outro canal; a versão instalada só usa o repositório da DPE
  const canalURL = () => (!app.isPackaged && process.env.EDUCSTAT_CANAL) || readCfg().canalDados || CANAL_PADRAO;
  const semEmbutida = () => app.isPackaged || process.env.EDUCSTAT_SEM_BASE_EMBUTIDA === '1';
  const origemSupa = () => { try { return supa ? new URL(supa.url()).origin : null; } catch { return null; } };
  const urlPermitido = (u) => { try { const x = new URL(u); if (origemSupa() && x.origin === origemSupa()) return true; if (!app.isPackaged && (process.env.EDUCSTAT_CANAL || process.env.EDUDATA_DRIVE) && (x.hostname === '127.0.0.1' || x.hostname === 'localhost')) return true; return x.protocol === 'https:' && (HOSTS.has(x.hostname) || x.hostname.endsWith('.googleusercontent.com')); } catch { return false; } };
  const lerAtual = () => { try { const a = JSON.parse(fs.readFileSync(path.join(BASE(), 'atual.json'), 'utf8')); if (a && /^[\w.-]{1,40}$/.test(a.versao) && fs.existsSync(path.join(BASE(), a.versao, 'codigos.json'))) return a; } catch {} return null; };
  let ATUAL = lerAtual();
  // um ficheiro de dados pedido pela interface (app://educstat/data/...) vem da base transferida; na versão de desenvolvimento, da pasta app/data
  function resolver(rel) {
    if (!relOk(rel)) return null;
    // 1.35: a população vem com o programa (regras novas: Dôa e Marara só desde 2017, sem estimativas)
    if (rel === 'populacao.json') { const p = path.join(APP_DIR, 'data', rel); if (fs.existsSync(p)) return p; }
    if (ATUAL) { const p = path.join(BASE(), ATUAL.versao, rel); if (fs.existsSync(p)) return p; }
    if (!semEmbutida() || rel === 'codigos.json') { const p = path.join(APP_DIR, 'data', rel); if (fs.existsSync(p)) return p; }
    return null;
  }
  const pronto = () => OBRIG.every((f) => !!resolver(f) && (f !== 'codigos.json' || !!ATUAL || !semEmbutida()));
  const estado = () => { const c = readCfg(); return { pronto: pronto(), versaoBase: ATUAL?.versao || null, instaladaEm: ATUAL?.em || null, origem: ATUAL ? ATUAL.origem : pronto() ? 'embutida' : null, appVersao: app.getVersion(), canal: canalURL(), ultima: c.ultimaVerificacao || null, portatil: !!process.env.PORTABLE_EXECUTABLE_FILE }; };

  const obter = (url, aoProgresso, limite) => obterCom(url, {}, limite, aoProgresso);
  async function obterCom(url, opc, limite, aoProgresso) {
    if (!urlPermitido(url)) throw new Error('Endereço de transferência não autorizado: ' + url);
    const ctl = new AbortController(); const t = setTimeout(() => ctl.abort(), /api\.github\.com|\/releases|canal\.json/.test(url) && !/\/download\//.test(url) ? 20000 : 20 * 60000);
    try {
      const r = await net.fetch(url, { signal: ctl.signal, redirect: 'follow', headers: { 'Cache-Control': 'no-cache', ...(opc?.headers || {}) } });
      if (!r.ok) throw new Error(r.status === 403 && /api\.github\.com/.test(url) ? 'O GitHub limitou as consultas deste endereço de internet (tente mais tarde).' : r.status === 404 && /releases\/latest/.test(url) ? 'Ainda não há Releases publicadas no GitHub.' : `O servidor respondeu ${r.status} (${url.split('/').pop().split('?')[0]}).`);
      if (r.url && !urlPermitido(r.url)) throw new Error('Redireccionamento para um endereço não autorizado.');
      const total = +r.headers.get('content-length') || 0; if (limite && total > limite) throw new Error('Ficheiro maior do que o permitido.');
      const rd = r.body.getReader(); const partes = []; let n = 0;
      for (;;) { const { done, value } = await rd.read(); if (done) break; partes.push(Buffer.from(value)); n += value.length; if (limite && n > limite) throw new Error('Ficheiro maior do que o permitido.'); aoProgresso?.(n, total); }
      return Buffer.concat(partes);
    } catch (e) { if (e.name === 'AbortError') throw new Error('A transferência demorou demasiado e foi cancelada.'); if (/ERR_INTERNET_DISCONNECTED|ERR_NAME_NOT_RESOLVED|ERR_CONNECTION|ERR_NETWORK|ERR_TIMED_OUT|ERR_PROXY/.test(String(e.message))) throw new Error('Sem ligação à internet (ou o GitHub não está acessível a partir deste computador).'); throw e; }
    finally { clearTimeout(t); }
  }
  const prefs = () => ({ canal: 'estavel', auto: true, ignorada: null, lembrarAte: null, historico: [], ...(readCfg().atualizacao || {}) });
  const gravarPrefs = (p) => { const c = readCfg(); c.atualizacao = { ...prefs(), ...p }; writeCfg(c); return c.atualizacao; };
  const historico = (texto) => { const p = prefs(); gravarPrefs({ historico: [{ em: new Date().toISOString(), texto }, ...(p.historico || [])].slice(0, 30) }); };
  const portatil = () => !!process.env.PORTABLE_EXECUTABLE_FILE;
  const apiURL = () => (!app.isPackaged && process.env.EDUDATA_API) || API_GH;
  const HG = { Accept: 'application/vnd.github+json', 'X-GitHub-Api-Version': '2022-11-28', 'User-Agent': 'EduData-Concept' };
  async function obterJSON(url, limite = 4 * 1048576) { const b = await obterCom(url, { headers: HG }, limite); return JSON.parse(b.toString('utf8')); }
  // última Release do GitHub (estável: /releases/latest; testes: a mais recente, incluindo pré-lançamentos)
  async function ultimaRelease() {
    const v = app.getVersion();
    if (prefs().canal === 'testes') { const l = await obterJSON(apiURL() + '/releases?per_page=15'); const rs = (Array.isArray(l) ? l : []).map((r) => releaseParaApp(r, v, portatil())).filter(Boolean).sort((a, b) => cmpVersao(b.versao, a.versao)); return rs[0] || null; }
    return releaseParaApp(await obterJSON(apiURL() + '/releases/latest'), v, portatil());
  }
  async function listaReleases() {
    const v = app.getVersion(); const f = path.join(app.getPath('userData'), 'releases-cache.json');
    try { const l = await obterJSON(apiURL() + '/releases?per_page=30'); const rs = (Array.isArray(l) ? l : []).map((r) => releaseParaApp(r, v, portatil())).filter(Boolean).sort((a, b) => cmpVersao(b.versao, a.versao)); fs.writeFileSync(f, JSON.stringify({ em: new Date().toISOString(), rs })); return { ok: true, origem: 'github', em: new Date().toISOString(), releases: rs }; }
    catch (e) { try { const c = JSON.parse(fs.readFileSync(f, 'utf8')); return { ok: true, origem: 'cache', em: c.em, releases: c.rs, erro: String(e.message || e) }; } catch { return { ok: false, origem: null, releases: [], erro: String(e.message || e) }; } }
  }
  async function verificar() {
    const v = app.getVersion();
    // o canal (dados de base e reserva do programa) e a Release do GitHub; a falha de um não impede o outro
    let c = {}; let erroCanal = null;
    try { const buf = await obter(canalURL() + (canalURL().includes('?') ? '&' : '?') + 't=' + Date.now(), null, 1048576); c = JSON.parse(buf.toString('utf8')); } catch (e) { erroCanal = String(e.message || e); }
    let rel = null; let erroGh = null; try { rel = await ultimaRelease(); } catch (e) { erroGh = String(e.message || e); }
    if (erroCanal && erroGh) throw new Error(erroGh);
    const ap0 = c.app || {}; const da = c.dados || {};
    // o programa vem da Release (versão, notas, .exe e SHA-256 do GitHub); o canal só completa o que faltar
    const ap = rel ? { versao: rel.versao, notas: rel.notas, obrigatoria: rel.obrigatoria || (!!ap0.obrigatoria && ap0.versao === rel.versao), minima: rel.minima || ap0.minima || null,
      instalador: rel.instalador ? { ...rel.instalador, sha256: rel.instalador.sha256 || (ap0.instalador?.nome === rel.instalador.nome ? ap0.instalador.sha256 : null) } : ap0.instalador || null,
      portatil: rel.portatil ? { ...rel.portatil, sha256: rel.portatil.sha256 || (ap0.portatil?.nome === rel.portatil.nome ? ap0.portatil.sha256 : null) } : ap0.portatil || null,
      data: rel.data, url: rel.url, nome: rel.nome, prerelease: rel.prerelease, fonte: 'github' } : { ...ap0, fonte: 'canal' };
    const res = {
      em: new Date().toISOString(),
      app: ap.versao ? { versao: ap.versao, notas: ap.notas || '', nova: cmpVersao(ap.versao, v) > 0, obrigatoria: !!ap.obrigatoria && cmpVersao(ap.versao, v) > 0, abaixoMinima: !!ap.minima && cmpVersao(v, ap.minima) < 0, minima: ap.minima || null, instalador: ap.instalador || null, portatil: ap.portatil || null } : null,
      dados: da.versao ? { versao: da.versao, notas: da.notas || '', nova: da.versao !== ATUAL?.versao, obrigatoria: !!da.obrigatoria && da.versao !== ATUAL?.versao, tam: +da.tam || 0, url: da.url, sha256: da.sha256, minApp: da.minApp || null, appInsuficiente: !!da.minApp && cmpVersao(v, da.minApp) < 0 } : null,
    };
    if (res.app) { res.app.bloquear = res.app.obrigatoria || res.app.abaixoMinima; Object.assign(res.app, { data: ap.data || null, url: ap.url || null, nome: ap.nome || null, prerelease: !!ap.prerelease, fonte: ap.fonte, ficheiro: (portatil() ? ap.portatil : ap.instalador) || null }); }
    const p = prefs(); if (res.app) { res.app.ignorada = !!p.ignorada && p.ignorada === res.app.versao && !res.app.bloquear; res.app.adiada = !!p.lembrarAte && new Date(p.lembrarAte) > new Date() && !res.app.bloquear; }
    res.avisos = [erroCanal && 'canal de dados indisponível', erroGh && 'GitHub indisponível'].filter(Boolean);
    const cfg = readCfg(); cfg.ultimaVerificacao = res; writeCfg(cfg);
    return res;
  }
  // no máximo uma verificação automática por dia; sem rede, devolve a última conhecida e não bloqueia nada
  async function verificarAuto() {
    const p = prefs(); const ult = readCfg().ultimaVerificacao;
    const recalc = (u) => { if (u?.app) { const q = prefs(); u.app.ignorada = !!q.ignorada && q.ignorada === u.app.versao && !u.app.bloquear; u.app.adiada = !!q.lembrarAte && new Date(q.lembrarAte) > new Date() && !u.app.bloquear; u.app.nova = cmpVersao(u.app.versao, app.getVersion()) > 0; if (!u.app.nova) { u.app.bloquear = false; u.app.obrigatoria = false; } } if (u?.dados) u.dados.nova = u.dados.versao !== ATUAL?.versao; return u; };
    if (!p.auto) return { ok: true, cache: true, desligada: true, ...(recalc(ult) || {}) };
    if (ult?.em && Date.now() - new Date(ult.em).getTime() < 864e5) return { ok: true, cache: true, ...recalc(ult) };
    try { return { ok: true, ...(await verificar()) }; } catch (e) { const c = readCfg(); c.ultimaVerificacao = { ...(ult || {}), em: new Date().toISOString(), falhou: String(e.message || e) }; writeCfg(c); historico('GitHub indisponível: verificação adiada para o dia seguinte'); return { ok: false, erro: String(e.message || e), ...(recalc(ult) || {}) }; }
  }
  // põe um pacote em uso: escreve numa pasta temporária, confirma, troca de forma atómica e guarda o pacote para poder ser passado a outro computador
  function instalar(gz, origem) {
    const { cab, mapa } = abrirPacote(gz);
    fs.mkdirSync(BASE(), { recursive: true });
    const tmp = path.join(BASE(), cab.versao + '.tmp'); fs.rmSync(tmp, { recursive: true, force: true });
    for (const [f, b] of mapa) { const p = path.join(tmp, f); if (!p.startsWith(tmp + path.sep)) throw new Error('caminho inválido'); fs.mkdirSync(path.dirname(p), { recursive: true }); fs.writeFileSync(p, b); }
    const fin = path.join(BASE(), cab.versao); const velha = fs.existsSync(fin) ? fin + '.velha' : null;
    if (velha) { fs.rmSync(velha, { recursive: true, force: true }); fs.renameSync(fin, velha); }
    fs.renameSync(tmp, fin); if (velha) fs.rmSync(velha, { recursive: true, force: true });
    fs.writeFileSync(path.join(BASE(), cab.versao + '.educdados'), gz);
    const anterior = ATUAL?.versao && ATUAL.versao !== cab.versao ? ATUAL.versao : ATUAL?.anterior || null;
    const novo = { versao: cab.versao, criado: cab.criado, em: new Date().toISOString(), origem, ficheiros: mapa.size, anterior };
    fs.writeFileSync(path.join(BASE(), 'atual.json'), JSON.stringify(novo, null, 1)); ATUAL = novo;
    // guarda só a versão actual e a anterior (para voltar atrás)
    for (const x of fs.readdirSync(BASE())) { const v = x.replace(/\.educdados$/, ''); if (x === 'atual.json' || v === novo.versao || v === anterior) continue; try { fs.rmSync(path.join(BASE(), x), { recursive: true, force: true }); } catch {} }
    return { ok: true, versao: cab.versao, ficheiros: mapa.size };
  }
  // sem dados ainda, qualquer pessoa no ecrã inicial pode transferir; depois, só quem tem sessão (não visitante)
  // 1.31.0: os dados de base só se transferem depois de entrar (sem dados, basta uma sessão; depois, uma conta que não seja de consulta)
  const podeMudarDados = () => { exigirSessao(); if (pronto() && !autenticado()) throw new Error('Entre com uma conta para actualizar os dados de base.'); };
  async function temDiscussions() {
    const c = readCfg(); if (c.repoInfo && Date.now() - new Date(c.repoInfo.em).getTime() < 7 * 864e5) return !!c.repoInfo.discussions;
    try { const r = await obterJSON(apiURL(), 1048576); const c2 = readCfg(); c2.repoInfo = { em: new Date().toISOString(), discussions: !!r.has_discussions }; writeCfg(c2); return !!r.has_discussions; } catch { return false; }
  }
  async function abrirSugestao(o) {
    const tipo = ['sugestao', 'erro', 'pergunta'].includes(o.tipo) ? o.tipo : 'sugestao';
    const titulo = String(o.titulo || '').replace(/[\r\n]+/g, ' ').trim().slice(0, 150);
    if (titulo.length < 4) return { ok: false, erro: 'Escreva um título com pelo menos 4 letras.' };
    const corpo = String(o.corpo || '').slice(0, 5000);
    const pre = { sugestao: '[Sugestão] ', erro: '[Erro] ', pergunta: '[Pergunta] ' }[tipo];
    const disc = tipo !== 'erro' && (await temDiscussions());
    const base = `https://github.com/${REPO}`;
    const u = disc ? `${base}/discussions/new?category=${tipo === 'pergunta' ? 'q-a' : 'ideas'}&title=${encodeURIComponent(titulo)}&body=${encodeURIComponent(corpo)}`
      : `${base}/issues/new?template=${tipo === 'erro' ? 'erro.md' : 'sugestao.md'}&labels=${encodeURIComponent(tipo === 'erro' ? 'erro' : tipo === 'pergunta' ? 'pergunta' : 'sugestão')}&title=${encodeURIComponent(pre + titulo)}&body=${encodeURIComponent(corpo)}`;
    if (!u.startsWith(base + '/')) return { ok: false, erro: 'endereço inválido' };
    await shell.openExternal(u.slice(0, 8000)); historico(`Sugestão aberta no GitHub (${disc ? 'Discussions' : 'Issues'})`);
    return { ok: true, destino: disc ? 'discussions' : 'issues', url: u.slice(0, 8000) };
  }
  // ---- 1.31.0: ficheiros de base no servidor (bases Access, Excel, cartografia, Carta Escolar, população do INE) ----
  // catálogo: educstat/ficheiros.json no repositório; os ficheiros são anexos de uma Release (até 2 GB cada).
  // Sem catálogo, lêem-se directamente os anexos da Release “ficheiros-base”.
  /** @type {Array<[RegExp, string]>} */
  const CATEG = [[/\.(mdb|accdb)(\.zip)?$/i, 'Bases Access'], [/shp|geojson|limite|carto/i, 'Cartografia'], [/carta|_CE[-_]/i, 'Carta Escolar'], [/popula|INE/i, 'População (INE)'], [/\.(xlsx?|xlsm|csv)$/i, 'Excel']];
  const categoriaDe = (n) => (CATEG.find(([re]) => re.test(n)) || [null, 'Outros'])[1];
  // 1.31.1: primeiro o espaço privado do Supabase (precisa da conta da organização neste computador); o GitHub fica como alternativa
  const BUCKET = 'ficheiros-base';
  async function cabSupa() { return { apikey: supa.chave(), Authorization: 'Bearer ' + (await supa.acesso()) }; }
  async function catalogoSupa() {
    if (!supa) return null;
    let H; try { H = await cabSupa(); } catch (e) { return { ok: false, semConta: true, erro: e.message, ficheiros: [] }; }
    const l = JSON.parse((await obterCom(supa.url() + '/rest/v1/educstat_ficheiros?select=*&order=categoria,titulo', { headers: H }, 2 * 1048576)).toString('utf8'));
    if (!Array.isArray(l)) return null;
    return { ok: true, origem: 'supabase', release: null, publicado: l.map((x) => x.enviado_em).sort().pop() || null,
      ficheiros: l.map((x) => ({ id: x.nome, titulo: x.titulo, descricao: x.descricao, nome: x.nome, categoria: x.categoria, formato: x.formato, tam: +x.tam, sha256: x.sha256, url: `supa:${x.nome}`, enviadoEm: x.enviado_em })) };
  }
  async function catalogoFicheiros() {
    let semConta = null;
    try { const c = await catalogoSupa(); if (c?.semConta) semConta = c; else if (c && c.ficheiros.length) return c; } catch (e) { semConta = { ok: false, erro: 'Servidor da DPE: ' + String(e.message || e), ficheiros: [] }; }
    const g = await catalogoGitHub(); if (g.ok && g.ficheiros.length) return semConta ? { ...g, aviso: 'Só os ficheiros públicos: este computador ainda não entrou com a conta da organização.' } : g;
    return semConta || g;
  }
  async function catalogoGitHub() {
    const url = canalURL().replace(/canal\.json(\?.*)?$/, 'ficheiros.json');
    try { const c = JSON.parse((await obter(url + '?t=' + Date.now(), null, 2 * 1048576)).toString('utf8')); if (Array.isArray(c.ficheiros)) return { ok: true, origem: 'catalogo', release: c.release || null, publicado: c.publicado || null, ficheiros: c.ficheiros.filter((f) => f && /^[\w.-]{1,80}$/.test(f.id || '') && f.url && urlPermitido(f.url)) }; } catch {}
    try { const r = await obterJSON(apiURL() + '/releases/tags/ficheiros-base'); const fs_ = (r.assets || []).map((a) => ({ id: a.name.replace(/[^\w.-]/g, '_'), titulo: a.name, nome: a.name, categoria: categoriaDe(a.name), url: a.browser_download_url, tam: +a.size || 0, sha256: (/^sha256:([0-9a-f]{64})$/i.exec(String(a.digest || '')) || [])[1] || null, formato: (a.name.split('.').pop() || '').toLowerCase() })); return { ok: true, origem: 'release', release: r.tag_name, publicado: r.published_at, ficheiros: fs_ }; }
    catch (e) { return { ok: false, erro: String(e.message || e), ficheiros: [] }; }
  }
  const pastaT = () => pastaTransferencias();
  const dentroT = (p) => { const b = path.resolve(pastaT()) + path.sep; const r = path.resolve(String(p || '')); return r.startsWith(b) && fs.existsSync(r) ? r : null; };
  async function transferirFicheiro(e, id) {
    const c = await catalogoFicheiros(); const f = (c.ficheiros || []).find((x) => x.id === id); if (!f) return { ok: false, erro: 'Ficheiro não encontrado no catálogo.' };
    if (!f.sha256) return { ok: false, erro: 'O catálogo não indica o SHA-256 deste ficheiro: por segurança não é transferido.' };
    const nome = String(f.nome || f.url.split('/').pop()).replace(/[^\w.\- ()]/g, '_').slice(0, 120); const sub = String(f.categoria || categoriaDe(nome)).replace(/[^\w ()çãõéíáúâêó-]/gi, '_').slice(0, 40);
    const supaUrl = /^supa:/.test(f.url) ? `${supa.url()}/storage/v1/object/authenticated/${BUCKET}/${encodeURIComponent(f.nome)}` : null;
    let ult = 0; const b = await obterCom(supaUrl || f.url, supaUrl ? { headers: await cabSupa() } : {}, 2048 * 1048576, (n, t) => { const now = Date.now(); if (now - ult > 250) { ult = now; try { e.sender.send('dados:progresso', { n, t: t || f.tam || 0, id }); } catch {} } });
    if (sha(b) !== String(f.sha256).toLowerCase()) return { ok: false, erro: 'O ficheiro transferido não confere com o SHA-256 do catálogo. Não foi guardado; tente de novo.' };
    const dir = path.join(pastaT(), sub); fs.mkdirSync(dir, { recursive: true }); const destino = path.join(dir, nome); fs.writeFileSync(destino, b);
    // um .zip com uma única base Access é aberto aqui, para poder ser importado directamente
    let extraido = null;
    if (/\.(mdb|accdb)\.zip$/i.test(nome)) { try { const { JSZip } = require('./lib/geo.cjs'); const z = await JSZip.loadAsync(b); const n = Object.keys(z.files).find((x) => /\.(mdb|accdb)$/i.test(x) && !/__MACOSX/.test(x)); if (n) { extraido = path.join(dir, path.basename(n)); fs.writeFileSync(extraido, await z.file(n).async('nodebuffer')); } } catch {} }
    historico(`Ficheiro de base transferido: ${nome}`);
    return { ok: true, caminho: extraido || destino, zip: extraido ? destino : null, nome: path.basename(extraido || destino) };
  }
  const transferidos = () => { const out = []; const d0 = pastaT(); if (!fs.existsSync(d0)) return out; for (const sub of fs.readdirSync(d0)) { const d = path.join(d0, sub); if (!fs.statSync(d).isDirectory()) continue; for (const n of fs.readdirSync(d)) { const p = path.join(d, n); const st = fs.statSync(p); if (st.isFile()) out.push({ nome: n, categoria: sub, caminho: p, tam: st.size, em: st.mtime.toISOString() }); } } return out; };
  // 1.31.1: a DPE publica um ficheiro no espaço privado (as bases Access são verificadas e comprimidas antes)
  const uidDe = (jwt) => { try { return JSON.parse(Buffer.from(String(jwt).split('.')[1], 'base64url').toString('utf8')).sub || null; } catch { return null; } };
  function verificarPrivacidadeMdb(buf) {
    /** @type {any} */ const MDBReader = require('mdb-reader').default || require('mdb-reader'); const r = new MDBReader(buf); const avisos = [];
    for (const t of r.getTableNames()) {
      const tb = r.getTable(t); const cols = tb.getColumnNames(); if (!tb.rowCount) continue;
      if (/^(user|users|utilizador(es)?)$/i.test(t)) { avisos.push(`a tabela “${t}” tem ${tb.rowCount} conta(s) com palavras-passe`); continue; }
      const sens = cols.filter((c) => /mail|telefone|telephone|phone|address|morada|endereco|password|senha|elaboratedby/i.test(c)); if (!sens.length) continue;
      const preench = tb.getData({ columns: sens }).some((row) => sens.some((c) => row[c] != null && String(row[c]).trim() !== ''));
      if (preench) avisos.push(`a tabela “${t}” tem dados pessoais (${sens.join(', ')})`);
    }
    return avisos;
  }
  async function publicarFicheiro(a = {}) {
    if (!adminProvincial()) return { ok: false, erro: 'Só o administrador da DPE publica ficheiros de base.' };
    const r = await dialog.showOpenDialog(getWin(), { title: 'Escolher o ficheiro a publicar', properties: ['openFile'], filters: [{ name: 'Ficheiros de base', extensions: ['mdb', 'accdb', 'zip', 'xls', 'xlsx', 'xlsm', 'csv', 'geojson', 'json', 'pdf'] }] });
    if (r.canceled || !r.filePaths[0]) return null;
    const orig = r.filePaths[0]; let buf = fs.readFileSync(orig); let nome = path.basename(orig).normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/[^\w.-]+/g, '_').replace(/_+/g, '_').slice(0, 110);
    if (/\.(mdb|accdb)$/i.test(nome)) {
      let av; try { av = verificarPrivacidadeMdb(buf); } catch (e) { return { ok: false, erro: 'Não foi possível ler a base Access: ' + e.message }; }
      if (av.length) return { ok: false, erro: `Esta base não pode ser publicada: ${av.join('; ')}. Use a cópia limpa (LIMPAR.bat) ou apague esses dados no Access e compacte a base.` };
      const { JSZip } = require('./lib/geo.cjs'); const z = new JSZip(); z.file(path.basename(orig), buf); buf = await z.generateAsync({ type: 'nodebuffer', compression: 'DEFLATE', compressionOptions: { level: 9 } }); nome += '.zip';
    }
    if (buf.length > 50 * 1048576) return { ok: false, erro: `O ficheiro tem ${(buf.length / 1048576).toFixed(1)} MB; o servidor aceita até 50 MB por ficheiro.` };
    let H; try { H = await cabSupa(); } catch (e) { return { ok: false, erro: e.message }; }
    // 1.31.2: publicação em duas fases — se o catálogo falhar depois de o ficheiro subir, um ficheiro novo é apagado (não fica
    // órfão no servidor); se substituía outro, o catálogo antigo deixa de coincidir (SHA-256) e a transferência é recusada até nova publicação
    let existia = false; try { const q = await net.fetch(`${supa.url()}/rest/v1/educstat_ficheiros?select=nome&nome=eq.${encodeURIComponent(nome)}`, { headers: H }); existia = q.ok && (await q.json()).length > 0; } catch {}
    const up = await net.fetch(`${supa.url()}/storage/v1/object/${BUCKET}/${encodeURIComponent(nome)}`, { method: 'POST', headers: { ...H, 'x-upsert': 'true', 'Content-Type': 'application/octet-stream' }, body: buf });
    if (!up.ok) return { ok: false, erro: `O servidor recusou o ficheiro (${up.status}): ${(await up.text()).slice(0, 200)}` };
    const reg = { nome, titulo: String(a.titulo || nome).slice(0, 200), descricao: String(a.descricao || '').slice(0, 1000), categoria: String(a.categoria || categoriaDe(nome)).slice(0, 40),
      formato: (nome.match(/\.((?:mdb|accdb)\.zip|[a-z0-9]+)$/i) || [])[1]?.toLowerCase() || '', tam: buf.length, sha256: sha(buf), enviado_em: new Date().toISOString(), enviado_por: uidDe(H.Authorization.slice(7)) };
    const rr = await net.fetch(`${supa.url()}/rest/v1/educstat_ficheiros?on_conflict=nome`, { method: 'POST', headers: { ...H, 'Content-Type': 'application/json', Prefer: 'resolution=merge-duplicates,return=minimal' }, body: JSON.stringify(reg) });
    if (!rr.ok) {
      const det = (await rr.text()).slice(0, 200); let apagado = false;
      if (!existia) { try { apagado = (await net.fetch(`${supa.url()}/storage/v1/object/${BUCKET}/${encodeURIComponent(nome)}`, { method: 'DELETE', headers: H })).ok; } catch {} }
      return { ok: false, erro: `O catálogo não foi actualizado (${rr.status}): ${det}. ${apagado ? 'O ficheiro enviado foi retirado do servidor; nada mudou.' : existia ? 'Os computadores continuam a ver a versão anterior no catálogo e recusam a transferência até publicar de novo.' : 'Tente publicar de novo.'}` };
    }
    historico(`Ficheiro de base publicado no servidor: ${nome}`);
    return { ok: true, nome, tam: buf.length, sha256: reg.sha256 };
  }
  async function retirarFicheiro(nome) {
    if (!adminProvincial()) return { ok: false, erro: 'Só o administrador da DPE retira ficheiros de base.' };
    if (!/^[\w.-]{1,120}$/.test(String(nome || ''))) return { ok: false, erro: 'Nome inválido.' };
    const H = await cabSupa();
    const d = await net.fetch(`${supa.url()}/storage/v1/object/${BUCKET}/${encodeURIComponent(nome)}`, { method: 'DELETE', headers: H });
    const t = await net.fetch(`${supa.url()}/rest/v1/educstat_ficheiros?nome=eq.${encodeURIComponent(nome)}`, { method: 'DELETE', headers: H });
    if (!t.ok) return { ok: false, erro: `Não foi possível retirar (${t.status}).` };
    historico(`Ficheiro de base retirado do servidor: ${nome}`); return { ok: true, ficheiroApagado: d.ok };
  }
  let EM_CURSO = false;
  // ---------------------------------------------------------------------------------------------------------------
  // 1.32: PASTA DE SINCRONIZAÇÃO NO GOOGLE DRIVE. A DPE partilha a pasta “EduData” com “Qualquer pessoa com a ligação”
  // (Leitor). Os computadores lêem a lista pela vista pública da pasta e transferem os ficheiros sem conta Google;
  // só a DPE escreve na pasta. Cada ficheiro fica em “Transferências/Drive/<subpasta>”, conferido com SHA-256.
  const DRV = () => (!app.isPackaged && process.env.EDUDATA_DRIVE) || null; // testes: servidor local que imita o Drive
  const idPasta = (l) => { const t = String(l || '').trim(); const m = t.match(/folders\/([\w-]{10,})/) || t.match(/[?&]id=([\w-]{10,})/) || t.match(/^([\w-]{20,})$/); return m ? m[1] : null; };
  const ent = (t) => String(t).replace(/&amp;/g, '&').replace(/&#39;/g, "'").replace(/&quot;/g, '"').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&#(\d+);/g, (_, n) => String.fromCharCode(+n));
  async function listarPasta(id, caminho = '', prof = 0, out = []) {
    if (prof > 4 || out.length > 800) return out;
    const url = DRV() ? `${DRV()}/embeddedfolderview?id=${id}` : `https://drive.google.com/embeddedfolderview?id=${encodeURIComponent(id)}`;
    const html = (await obterCom(url, { headers: { 'Accept-Language': 'pt-PT,pt;q=0.9' } }, 8 * 1048576)).toString('utf8');
    if (!/flip-entry|flip-list|folder-view/i.test(html) && /accounts\.google\.com|ServiceLogin/i.test(html)) throw new Error('A pasta não está partilhada com “Qualquer pessoa com a ligação” (Leitor).');
    const re = /<div class="flip-entry" id="entry-([\w-]+)"[\s\S]*?<a href="([^"]+)"[\s\S]*?<div class="flip-entry-title">([\s\S]*?)<\/div>[\s\S]*?<div class="flip-entry-last-modified"><div>([\s\S]*?)<\/div>/g;
    let m; const pastas = [];
    while ((m = re.exec(html))) { const [, fid, href, nome0, mod] = m; const nome = ent(nome0.trim());
      if (/\/folders\//.test(href)) pastas.push([fid, nome]);
      else out.push({ id: fid, nome, sub: caminho, caminho: caminho ? `${caminho}/${nome}` : nome, mod: ent(mod.trim()), tipo: /docs\.google\.com\/spreadsheets/.test(href) ? 'folha' : /docs\.google\.com\//.test(href) ? 'documento' : 'ficheiro' }); }
    for (const [fid, nome] of pastas) await listarPasta(fid, caminho ? `${caminho}/${nome}` : nome, prof + 1, out);
    return out;
  }
  const seguroNome = (n) => String(n || 'ficheiro').replace(/[\\/:*?"<>|]+/g, '_').replace(/^\.+/, '').slice(0, 120) || 'ficheiro';
  async function baixarDrive(e, f) {
    if (!f || !/^[\w-]{10,}$/.test(f.id || '')) throw new Error('Ficheiro inválido.');
    let nome = seguroNome(f.nome); const folha = f.tipo === 'folha'; if (folha && !/\.xlsx$/i.test(nome)) nome += '.xlsx';
    const url = DRV() ? `${DRV()}/download?id=${f.id}` : folha ? `https://docs.google.com/spreadsheets/d/${f.id}/export?format=xlsx` : `https://drive.usercontent.google.com/download?id=${encodeURIComponent(f.id)}&export=download&confirm=t`;
    const b = await obterCom(url, {}, 400 * 1048576, (n, t) => { try { e.sender.send('dados:progresso', { id: nome, n, t }); } catch {} });
    if (b.length < 4096 && /<html|<!doctype/i.test(b.subarray(0, 300).toString('utf8'))) throw new Error(`“${f.nome}” não se pode transferir: confirme que está partilhado com “Qualquer pessoa com a ligação”.`);
    // 1.33: ligação directa — lê o ficheiro da pasta e entrega-o ao programa, sem o guardar no disco
    if (f.semGravar) return { ok: true, nome, tam: b.length, sha256: crypto.createHash('sha256').update(b).digest('hex'), dados: b.buffer.slice(b.byteOffset, b.byteOffset + b.byteLength) };
    const subs = String(f.sub || '').split('/').map(seguroNome).filter((x) => x && x !== '..');
    const dir = path.join(pastaT(), 'Drive', ...subs); fs.mkdirSync(dir, { recursive: true }); const p = path.join(dir, nome);
    fs.writeFileSync(p + '.parcial', b); fs.renameSync(p + '.parcial', p);
    return { ok: true, caminho: p, nome, tam: b.length, sha256: crypto.createHash('sha256').update(b).digest('hex') };
  }
  ipcMain.handle('drive:op', async (e, op, a) => {
    exigirSessao(); if (!autenticado()) return { ok: false, erro: 'Entre com uma conta para usar a pasta de sincronização.' };
    try {
      if (op === 'listar') { const id = idPasta(a); if (!id) return { ok: false, erro: 'Ligação da pasta inválida: copie a ligação de partilha da pasta (…/drive/folders/…).' }; const l = await listarPasta(id); return { ok: true, id, ficheiros: l }; }
      if (op === 'baixar') return await baixarDrive(e, a);
      if (op === 'abrir') return await baixarDrive(e, { ...(a || {}), semGravar: true });
      if (op === 'guardarCopia') { const p = dentroT(a); if (!p) return { ok: false, erro: 'Ficheiro fora da pasta de transferências.' }; const r = await dialog.showSaveDialog(getWin(), { title: 'Guardar uma cópia', defaultPath: path.join(app.getPath('documents'), path.basename(p)) }); if (r.canceled || !r.filePath) return null; fs.copyFileSync(p, r.filePath); return { ok: true, caminho: r.filePath }; }
      if (op === 'ler') { const p = dentroT(a); if (!p) return { ok: false, erro: 'Ficheiro fora da pasta de transferências.' }; const b = fs.readFileSync(p); if (b.length > 120 * 1048576) return { ok: false, erro: 'Ficheiro grande demais.' }; return { ok: true, nome: path.basename(p), dados: b.buffer.slice(b.byteOffset, b.byteOffset + b.byteLength) }; }
      return { ok: false, erro: 'Operação desconhecida.' };
    } catch (er) { return { ok: false, erro: String(er.message || er) }; }
  });
  ipcMain.handle('dados:op', async (e, op, a) => {
    if (op === 'estado') return estado();
    if (op === 'verificar') { try { const r = await verificar(); historico(`Verificação: ${r.app?.nova ? 'versão ' + r.app.versao + ' disponível' : 'programa actualizado'}${r.dados?.nova ? '; dados ' + r.dados.versao + ' disponíveis' : ''}`); return { ok: true, ...r }; } catch (er) { historico('GitHub indisponível na verificação manual'); return { ok: false, erro: String(er.message || er) }; } }
    if (op === 'verificarAuto') return verificarAuto();
    if (op === 'releases') return listaReleases();
    if (op === 'changelog') { for (const f of [path.join(__dirname, 'CHANGELOG.md'), path.join(APP_DIR, '..', 'CHANGELOG.md')]) { try { return { ok: true, texto: fs.readFileSync(f, 'utf8').slice(0, 400000) }; } catch {} } return { ok: false, texto: '' }; }
    if (op === 'preferencias') { const p = prefs(); return { canal: p.canal, auto: p.auto, ignorada: p.ignorada, lembrarAte: p.lembrarAte, historico: p.historico || [] }; }
    if (op === 'ignorar') { const v = versaoDeTag(a); if (!v) return { ok: false }; gravarPrefs({ ignorada: v, lembrarAte: null }); historico(`Versão ${v} ignorada`); return { ok: true }; }
    if (op === 'lembrar') { const d = Math.min(30, Math.max(1, +a || 1)); const ate = new Date(Date.now() + d * 864e5).toISOString(); gravarPrefs({ lembrarAte: ate }); historico(`Lembrar da actualização daqui a ${d} dia(s)`); return { ok: true, ate }; }
    if (op === 'repor') { gravarPrefs({ ignorada: null, lembrarAte: null }); historico('Versão ignorada reposta'); return { ok: true }; }
    if (op === 'definir') { exigirSessao(); const o = a || {}; const q = {}; if (o.canal === 'estavel' || o.canal === 'testes') q.canal = o.canal; if (typeof o.auto === 'boolean') q.auto = o.auto; gravarPrefs(q); const c = readCfg(); delete c.ultimaVerificacao?.em; writeCfg(c); return { ok: true }; }
    if (op === 'sugestao') return abrirSugestao(a || {});
    if (['ficheiros', 'transferirFicheiro', 'transferidos', 'abrirTransferido', 'mostrarTransferido', 'usarFicheiro', 'naoUsar', 'abrirPastaT', 'exportarLimites', 'publicarFicheiro', 'retirarFicheiro'].includes(op)) {
      exigirSessao(); if (!autenticado()) return { ok: false, erro: 'Entre com uma conta para transferir ficheiros de base.' };
      if (op === 'ficheiros') return catalogoFicheiros();
      if (op === 'transferidos') return { ok: true, pasta: pastaT(), lista: transferidos() };
      if (op === 'transferirFicheiro') { try { return await transferirFicheiro(e, String(a || '')); } catch (er) { return { ok: false, erro: String(er.message || er) }; } }
      if (op === 'publicarFicheiro') { try { return await publicarFicheiro(a || {}); } catch (er) { return { ok: false, erro: String(er.message || er) }; } }
      if (op === 'retirarFicheiro') { try { return await retirarFicheiro(a); } catch (er) { return { ok: false, erro: String(er.message || er) }; } }
      if (op === 'naoUsar') { largar(null); return { ok: true }; }
      if (op === 'exportarLimites') {
        const cam = (a && Array.isArray(a.camadas) ? a.camadas : []).filter((c) => Array.isArray(c) && /^(distritos|postos|localidades)$/.test(c[0]) && typeof c[1] === 'string' && c[1].length < 200 * 1048576);
        if (!cam.length) return { ok: false, erro: 'Sem limites para exportar.' };
        const { JSZip } = require('./lib/geo.cjs'); const z = new JSZip();
        for (const [k, g] of cam) { JSON.parse(g); z.file(`Tete_limites_${k}.geojson`, g); }
        z.file('LEIA-ME.txt', `Limites administrativos da província de Tete (EduData Concept)\r\nSistema de coordenadas: WGS 84 (EPSG:4326)\r\nCamadas: ${cam.map((c) => c[0]).join(', ')}\r\nGerado em ${new Date().toISOString()}\r\nAutor: Alberto Adélia Manhice — DPE Tete\r\n`);
        const dir = path.join(pastaT(), 'Para publicar'); fs.mkdirSync(dir, { recursive: true }); const f = path.join(dir, 'Tete_limites_geojson.zip');
        fs.writeFileSync(f, await z.generateAsync({ type: 'nodebuffer', compression: 'DEFLATE' })); shell.showItemInFolder(f); return { ok: true, caminho: f };
      }
      if (op === 'abrirPastaT') { fs.mkdirSync(pastaT(), { recursive: true }); await shell.openPath(pastaT()); return { ok: true }; }
      const p = dentroT(a); if (!p) return { ok: false, erro: 'Ficheiro fora da pasta de transferências.' };
      if (op === 'mostrarTransferido') { shell.showItemInFolder(p); return { ok: true }; }
      if (op === 'abrirTransferido') { if (!/\.(xlsx?|xlsm|csv|pdf|docx?|geojson|json|zip|mdb|accdb)$/i.test(p)) return { ok: false, erro: 'Tipo de ficheiro não permitido.' }; const r = await shell.openPath(p); return r ? { ok: false, erro: r } : { ok: true }; }
      if (op === 'usarFicheiro') { if (!/\.(mdb|accdb|zip|shp|xlsx?|csv|geojson|json)$/i.test(p)) return { ok: false, erro: 'Este ficheiro não se importa directamente.' }; largar(p); return { ok: true }; }
    }
    if (op === 'transferir' || op === 'transferirDrive' || op === 'importar' || op === 'exportar' || op === 'reverter') podeMudarDados();
    if (EM_CURSO && (op === 'transferir' || op === 'transferirDrive' || op === 'importar')) return { ok: false, erro: 'Já há uma transferência em curso.' };
    try {
      if (op === 'transferir') {
        EM_CURSO = true;
        const c = await verificar(); const d = c.dados; if (!d?.url || !d?.sha256) return { ok: false, erro: 'O canal não indica nenhum pacote de dados.' };
        if (d.appInsuficiente) return { ok: false, erro: `Estes dados precisam da versão ${d.minApp} do programa ou mais recente. Actualize primeiro o programa.` };
        let ult = 0; const gz = await obter(d.url, (n, t) => { const now = Date.now(); if (now - ult > 250) { ult = now; try { e.sender.send('dados:progresso', { n, t: t || d.tam || 0 }); } catch {} } }, 300 * 1048576);
        if (sha(gz) !== d.sha256) return { ok: false, erro: 'O pacote transferido não confere com o SHA-256 publicado (transferência estragada ou ficheiro alterado). Nada foi alterado; tente de novo.' };
        return instalar(gz, 'transferida');
      }
      // 1.34: o pacote de dados de base está na pasta EduData do Google Drive (subpasta Bases): lê-se sem gravar e instala-se
      if (op === 'transferirDrive') {
        EM_CURSO = true;
        const r = await baixarDrive(e, { id: a?.id, nome: a?.nome || 'dados.edudata', semGravar: true });
        if (!r?.ok) return { ok: false, erro: r?.erro || 'Não foi possível ler o pacote da pasta.' };
        const x = instalar(Buffer.from(r.dados), 'Google Drive'); historico(`Dados de base ${x.versao} instalados a partir da pasta EduData (Google Drive)`); return { ...x, sha256: r.sha256 };
      }
      if (op === 'versaoInstalada') return { ok: true, versao: ATUAL?.versao || null };
      if (op === 'importar') {
        EM_CURSO = true;
        const r = await dialog.showOpenDialog(getWin(), { title: 'Escolher o ficheiro de dados de base (.edudata)', properties: ['openFile'], filters: [{ name: 'Dados de base do EduData Concept', extensions: ['edudata', 'educdados'] }] });
        if (r.canceled || !r.filePaths[0]) return null;
        const st = fs.statSync(r.filePaths[0]); if (st.size > 300 * 1048576) return { ok: false, erro: 'Ficheiro demasiado grande.' };
        return instalar(fs.readFileSync(r.filePaths[0]), 'ficheiro');
      }
      if (op === 'exportar') {
        if (!ATUAL) return { ok: false, erro: 'Este computador usa os dados embutidos (versão de desenvolvimento): não há pacote para exportar.' };
        const src = path.join(BASE(), ATUAL.versao + '.educdados'); if (!fs.existsSync(src)) return { ok: false, erro: 'O pacote original já não está guardado neste computador.' };
        const r = await dialog.showSaveDialog(getWin(), { title: 'Guardar os dados de base para outro computador', defaultPath: path.join(app.getPath('documents'), `EduData_Dados_Base_${ATUAL.versao}.edudata`), filters: [{ name: 'Dados de base do EduData Concept', extensions: ['edudata'] }] });
        if (r.canceled || !r.filePath) return null; fs.copyFileSync(src, r.filePath); return { ok: true, caminho: r.filePath };
      }
      if (op === 'reverter') {
        const ant = ATUAL?.anterior; const src = ant && path.join(BASE(), ant + '.educdados');
        if (!ant || !fs.existsSync(src)) return { ok: false, erro: 'Não há versão anterior dos dados guardada neste computador.' };
        return instalar(fs.readFileSync(src), 'reposta');
      }
      if (op === 'transferirApp') {
        exigirSessao();
        const c = await verificar(); const tipo = process.env.PORTABLE_EXECUTABLE_FILE ? 'portatil' : 'instalador'; const f = c.app?.[tipo];
        if (!c.app?.nova || !f?.url) return { ok: false, erro: 'Não há versão nova do programa para transferir.' };
        if (!f.sha256) return { ok: false, erro: 'A Release não indica o SHA-256 deste ficheiro: por segurança, transfira-o pela página da Release e confirme-o com a DPE.' };
        let ult = 0; const b = await obter(f.url, (n, t) => { const now = Date.now(); if (now - ult > 250) { ult = now; try { e.sender.send('dados:progresso', { n, t: t || f.tam || 0 }); } catch {} } }, 600 * 1048576);
        if (sha(b) !== f.sha256) return { ok: false, erro: 'O ficheiro transferido não confere com o SHA-256 publicado. Não foi guardado; tente de novo.' };
        const nome = String(f.nome || `EduData_Concept_${tipo}_${c.app.versao}.exe`).replace(/[^\w.\-]/g, '_');
        const destino = path.join(app.getPath('downloads'), nome); fs.writeFileSync(destino, b); historico(`Transferida a versão ${c.app.versao} (SHA-256 conferido)`);
        return { ok: true, caminho: destino, tipo, versao: c.app.versao };
      }
      // 1.32: actualização automática — transfere em segundo plano; o instalador instala-se em silêncio ao fechar o programa
      // (ou já, a pedido); a versão portátil fica ao lado da actual e é a que abre da próxima vez
      if (op === 'autoAtualizar') {
        exigirSessao(); const c = await verificar(); const tipo = portatil() ? 'portatil' : 'instalador'; const f = c.app?.[tipo];
        if (!c.app?.nova || !f?.url || !f.sha256) return { ok: false, semNova: !c.app?.nova };
        const pend = readCfg().atualPendente; if (pend?.versao === c.app.versao && pend.tipo === tipo && fs.existsSync(pend.caminho)) return { ok: true, ...pend, ja: true };
        const b = await obter(f.url, null, 600 * 1048576); if (sha(b) !== f.sha256) return { ok: false, erro: 'O ficheiro transferido não confere com o SHA-256 publicado.' };
        const nome = String(f.nome || `EduData_Concept_${tipo}_${c.app.versao}.exe`).replace(/[^\w.\-]/g, '_');
        const pastas = tipo === 'portatil' ? [path.dirname(process.env.PORTABLE_EXECUTABLE_FILE), app.getPath('downloads')] : [path.join(app.getPath('userData'), 'atualizacao')];
        let destino = null; for (const d of pastas) { try { fs.mkdirSync(d, { recursive: true }); const p = path.join(d, nome); fs.writeFileSync(p + '.parcial', b); fs.renameSync(p + '.parcial', p); destino = p; break; } catch {} }
        if (!destino) return { ok: false, erro: 'Não foi possível guardar a versão nova.' };
        const novo = { tipo, versao: c.app.versao, caminho: destino, sha256: f.sha256, em: new Date().toISOString() }; const cfg = readCfg(); cfg.atualPendente = novo; writeCfg(cfg);
        historico(`Versão ${c.app.versao} transferida em segundo plano (SHA-256 conferido)`); return { ok: true, ...novo };
      }
      if (op === 'instalarAgora') { exigirSessao(); const r = lancarPendente(true); if (!r) return { ok: false, erro: 'Não há nenhuma versão nova pronta.' }; setTimeout(() => app.quit(), 600); return { ok: true }; }
      if (op === 'abrirInstalador') {
        exigirSessao(); const p = String(a || ''); if (!p.startsWith(app.getPath('downloads') + path.sep) || !/\.exe$/i.test(p) || !fs.existsSync(p)) return { ok: false, erro: 'Ficheiro inválido.' };
        if (process.env.PORTABLE_EXECUTABLE_FILE) { shell.showItemInFolder(p); return { ok: true, pasta: true }; }
        await shell.openPath(p); setTimeout(() => app.quit(), 1500); return { ok: true };
      }
    } catch (er) { return { ok: false, erro: String(er.message || er) }; }
    finally { if (op === 'transferir' || op === 'transferirDrive' || op === 'importar') EM_CURSO = false; }
    throw new Error('operação desconhecida');
  });
  // versão nova pronta e conferida (e ainda mais nova do que esta)
  function pendenteValido() {
    const p = readCfg().atualPendente; if (!p?.caminho) return null;
    const ok = fs.existsSync(p.caminho) && cmpVersao(p.versao, app.getVersion()) > 0 && (() => { try { return sha(fs.readFileSync(p.caminho)) === p.sha256; } catch { return false; } })();
    if (!ok) { const c = readCfg(); delete c.atualPendente; writeCfg(c); if (fs.existsSync(p.caminho) && cmpVersao(p.versao, app.getVersion()) <= 0 && p.tipo === 'instalador') { try { fs.unlinkSync(p.caminho); } catch {} } return null; }
    return p;
  }
  // instalador: corre em silêncio (/S); com “reabrir”, o programa volta a abrir já actualizado. Portátil: abre o novo
  function lancarPendente(reabrir) {
    const p = pendenteValido(); if (!p) return null; const { spawn } = require('child_process');
    try { if (p.tipo === 'instalador') spawn(p.caminho, ['/S', ...(reabrir ? ['--force-run'] : [])], { detached: true, stdio: 'ignore', windowsHide: true }).unref(); else abrirDepois(p.caminho); }
    catch (e) { console.warn('actualização', e); return null; }
    historico(`Versão ${p.versao} ${p.tipo === 'instalador' ? 'a instalar em silêncio' : 'aberta (portátil)'}`); return p;
  }
  // abre um programa uns segundos depois (quando este já fechou e largou o bloqueio de instância única)
  function abrirDepois(exe) { const { spawn } = require('child_process');
    if (process.platform === 'win32') spawn('cmd.exe', ['/d', '/c', `ping -n 4 127.0.0.1 >nul & start "" "${exe.replace(/"/g, '')}"`], { detached: true, stdio: 'ignore', windowsHide: true }).unref();
    else spawn('sh', ['-c', 'sleep 3; "$0"', exe], { detached: true, stdio: 'ignore' }).unref(); }
  // ao fechar o programa: o instalador pendente instala-se sozinho
  function aoSair() { try { const p = pendenteValido(); if (p?.tipo === 'instalador' && prefs().auto !== false) { lancarPendente(false); const c = readCfg(); c.atualPendente = { ...p, lancado: new Date().toISOString() }; writeCfg(c); } } catch {} }
  // ao abrir a versão portátil antiga: se já houver uma mais nova transferida, abre essa e fecha esta
  function aoIniciarPortatil() {
    if (!portatil()) return false; try {
      const c = readCfg(); const eu = process.env.PORTABLE_EXECUTABLE_FILE;
      // a versão nova, já a correr: a cópia antiga (com o nome de sempre) passa a ter o programa novo, para os atalhos continuarem a servir
      if (c.portatilTrocar && c.portatilTrocar.de === eu && fs.existsSync(c.portatilTrocar.para)) { const t = c.portatilTrocar; setTimeout(() => { try { fs.copyFileSync(eu, t.para); const c2 = readCfg(); c2.portatilApagar = eu; delete c2.portatilTrocar; writeCfg(c2); } catch {} }, 8000); return false; }
      if (c.portatilApagar && c.portatilApagar !== eu) { try { fs.unlinkSync(c.portatilApagar); } catch {} delete c.portatilApagar; writeCfg(c); }
      const p = pendenteValido(); if (!p || p.tipo !== 'portatil' || p.caminho === eu) return false;
      c.portatilTrocar = { de: p.caminho, para: eu }; delete c.atualPendente; writeCfg(c);
      abrirDepois(p.caminho); return true;
    } catch { return false; }
  }
  return { resolver, pronto, estado, aoSair, aoIniciarPortatil };
};
module.exports.criarPacote = criarPacote;
module.exports.abrirPacote = abrirPacote;
module.exports.cmpVersao = cmpVersao;
module.exports.versaoDeTag = versaoDeTag;
module.exports.marcaRelease = marcaRelease;
module.exports.assetExe = assetExe;
module.exports.releaseParaApp = releaseParaApp